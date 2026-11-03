// Package stream provides SSE framing and incremental detection primitives.
package stream

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

var (
	ErrEventTooLarge = errors.New("sse event exceeds size limit")
	ErrMalformed     = errors.New("malformed sse stream")
)

type Event struct {
	Type string
	Data []byte
	Raw  []byte
}

type Framer struct {
	br  *bufio.Reader
	max int
}

func NewFramer(r io.Reader, maxEventBytes int) *Framer {
	if maxEventBytes <= 0 {
		maxEventBytes = 1 << 20
	}
	return &Framer{br: bufio.NewReaderSize(r, 64<<10), max: maxEventBytes}
}

// Next returns the next complete SSE event. The final event is returned at EOF
// even if the upstream omitted the trailing blank line.
func (f *Framer) Next() (Event, error) {
	var (
		lines   [][]byte
		typ     string
		raw     bytes.Buffer
		started bool
	)

	dispatch := func() (Event, bool) {
		if !started {
			return Event{}, false
		}
		data := bytes.Join(lines, []byte("\n"))
		return Event{Type: typ, Data: data, Raw: raw.Bytes()}, true
	}

	for {
		line, err := f.readLine()
		if len(line) > 0 {
			raw.Write(line)
			line = bytes.TrimRight(line, "\r\n")
			if len(line) == 0 {
				if ev, ok := dispatch(); ok {
					return ev, nil
				}
				started = false
				typ = ""
				lines = nil
				raw.Reset()
				if err != nil {
					return Event{}, err
				}
				continue
			}
			if line[0] == ':' {
				// comment / keepalive: does not start an event
			} else {
				started = true
				field, value, _ := bytes.Cut(line, []byte(":"))
				value = bytes.TrimPrefix(value, []byte(" "))
				switch string(field) {
				case "data":
					lines = append(lines, value)
				case "event":
					typ = string(value)
				}
			}
			if raw.Len() > f.max {
				f.resync()
				return Event{}, ErrEventTooLarge
			}
		}
		if err != nil {
			if ev, ok := dispatch(); ok {
				return ev, nil
			}
			if errors.Is(err, io.EOF) {
				return Event{}, io.EOF
			}
			return Event{}, err
		}
	}
}

// readLine reads through a line terminator, supporting LF, CRLF and bare CR.
func (f *Framer) readLine() ([]byte, error) {
	var buf []byte
	for {
		b, err := f.br.ReadByte()
		if err != nil {
			return buf, err
		}
		buf = append(buf, b)
		if b == '\n' {
			return buf, nil
		}
		if b == '\r' {
			next, err := f.br.Peek(1)
			if err == nil && len(next) == 1 && next[0] == '\n' {
				buf = append(buf, '\n')
				_, _ = f.br.ReadByte()
				return buf, nil
			}
			return buf, nil
		}
		if len(buf) > f.max {
			return buf, nil
		}
	}
}

func (f *Framer) resync() {
	for {
		line, err := f.readLine()
		if err != nil {
			return
		}
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			return
		}
	}
}
