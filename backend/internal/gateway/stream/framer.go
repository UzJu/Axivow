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
	// pending holds bytes already consumed from br that belong to a later line.
	// readLine only fills it when a line ends before the end of a buffered
	// chunk (bare CR followed by more bytes, or an over-long line cut).
	pending []byte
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
			start := raw.Len()
			raw.Write(line)
			// Parse the copy inside raw so data-field slices stay valid even
			// when a later readLine refills the underlying bufio buffer.
			line = bytes.TrimRight(raw.Bytes()[start:], "\r\n")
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
// The returned slice includes the terminator exactly as it appeared upstream
// (so Framer keeps Event.Raw byte-identical) and is only valid until the next
// call. Lines longer than max are cut after max+1 bytes without a terminator,
// leaving the remainder buffered for resync.
func (f *Framer) readLine() ([]byte, error) {
	var line []byte // set once the line spans more than one buffered chunk
	for {
		var (
			chunk []byte
			err   error
			owned bool // chunk comes from f.pending and may be sliced in place
		)
		if len(f.pending) > 0 {
			chunk, f.pending = f.pending, nil
			owned = true
		} else {
			chunk, err = f.br.ReadSlice('\n')
		}

		nl := -1
		if !owned && err == nil {
			// ReadSlice includes the delimiter, so the chunk ends with '\n'.
			nl = len(chunk) - 1
		} else {
			nl = bytes.IndexByte(chunk, '\n')
		}
		cr := bytes.IndexByte(chunk, '\r')

		if cr >= 0 && (nl < 0 || cr < nl) {
			end := cr + 1
			if nl == end {
				end++ // CRLF
			} else if nl < 0 && cr == len(chunk)-1 && (owned || err == bufio.ErrBufferFull) {
				// The CR sits at the end of the buffered window; check whether
				// the next byte is LF. Copy first: ReadByte may refill buffer.
				out := append(line, chunk[:end]...)
				if b, rerr := f.br.ReadByte(); rerr == nil {
					if b == '\n' {
						out = append(out, '\n')
					} else {
						f.pending = []byte{b}
					}
				}
				return out, nil
			}
			if rest := chunk[end:]; len(rest) > 0 {
				if owned {
					f.pending = rest
				} else {
					f.pending = append([]byte(nil), rest...)
				}
			}
			return appendLine(line, chunk[:end]), nil
		}
		if nl >= 0 {
			if rest := chunk[nl+1:]; len(rest) > 0 {
				if owned {
					f.pending = rest
				} else {
					f.pending = append([]byte(nil), rest...)
				}
			}
			return appendLine(line, chunk[:nl+1]), nil
		}

		// No terminator in this chunk: keep reading. The chunk aliases the
		// bufio buffer, so it must be copied before the next read.
		line = append(line, chunk...)
		if len(line) > f.max {
			out := line[:f.max+1]
			f.pending = append([]byte(nil), line[f.max+1:]...)
			return out, nil
		}
		if !owned && err != bufio.ErrBufferFull {
			return line, err
		}
	}
}

func appendLine(line, chunk []byte) []byte {
	if line == nil {
		return chunk
	}
	return append(line, chunk...)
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
