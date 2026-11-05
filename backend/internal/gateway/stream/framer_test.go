package stream

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestFramer(t *testing.T) {
	in := ": ping\n\nevent: delta\ndata: {\"a\":1}\ndata: {\"b\":2}\n\ndata: [DONE]\n\n"
	f := NewFramer(strings.NewReader(in), 1<<20)
	ev, err := f.Next()
	if err != nil || ev.Type != "delta" || string(ev.Data) != "{\"a\":1}\n{\"b\":2}" {
		t.Fatalf("%+v %v", ev, err)
	}
	ev, err = f.Next()
	if err != nil || string(ev.Data) != "[DONE]" {
		t.Fatalf("%+v %v", ev, err)
	}
	if _, err = f.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("want EOF, got %v", err)
	}
}

func TestFramerCRLFAndBareCR(t *testing.T) {
	for _, in := range []string{"data: a\r\n\r\n", "data: a\r\r", "data: a\n\n"} {
		f := NewFramer(strings.NewReader(in), 1<<20)
		ev, err := f.Next()
		if err != nil || string(ev.Data) != "a" {
			t.Fatalf("%q: %+v %v", in, ev, err)
		}
	}
}

func TestFramerTooLarge(t *testing.T) {
	f := NewFramer(strings.NewReader("data: "+strings.Repeat("x", 100)+"\n\ndata: ok\n\n"), 50)
	if _, err := f.Next(); !errors.Is(err, ErrEventTooLarge) {
		t.Fatalf("got %v", err)
	}
	ev, err := f.Next()
	if err != nil || string(ev.Data) != "ok" {
		t.Fatalf("after resync: %+v %v", ev, err)
	}
}

func TestFramerFlushesTrailingEvent(t *testing.T) {
	f := NewFramer(strings.NewReader("data: tail"), 1<<20)
	ev, err := f.Next()
	if err != nil || string(ev.Data) != "tail" {
		t.Fatalf("%+v %v", ev, err)
	}
}

func FuzzFramer(f *testing.F) {
	f.Add([]byte("data: a\n\n"))
	f.Add([]byte("data: a\r\r"))
	f.Add([]byte("event: e\r\ndata: a\r\ndata: b\r\n\r\n: c\n\ndata: tail"))
	f.Fuzz(func(t *testing.T, b []byte) {
		want := collectEvents(t, NewFramer(bytes.NewReader(b), 1<<20))
		for _, limit := range []int{1, 2, 3, 7} {
			in := &limitReader{r: bytes.NewReader(b), max: limit}
			got := collectEvents(t, NewFramer(in, 1<<20))
			if !equalEvents(got, want) {
				t.Fatalf("chunk limit %d parsed differently:\n got %v\nwant %v", limit, summarize(got), summarize(want))
			}
		}
	})
}

// limitReader caps every Read, simulating fragmented network delivery.
type limitReader struct {
	r   io.Reader
	max int
}

func (l *limitReader) Read(p []byte) (int, error) {
	if len(p) > l.max {
		p = p[:l.max]
	}
	return l.r.Read(p)
}

func collectEvents(t *testing.T, f *Framer) []Event {
	t.Helper()
	var out []Event
	for i := 0; i < 1000; i++ {
		ev, err := f.Next()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, ErrEventTooLarge) {
				return out
			}
			t.Fatalf("Next: %v", err)
		}
		out = append(out, ev)
	}
	return out
}

func equalEvents(a, b []Event) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || !bytes.Equal(a[i].Data, b[i].Data) || !bytes.Equal(a[i].Raw, b[i].Raw) {
			return false
		}
	}
	return true
}

func summarize(events []Event) []string {
	out := make([]string, len(events))
	for i, ev := range events {
		out[i] = fmt.Sprintf("{%s %q %q}", ev.Type, ev.Data, ev.Raw)
	}
	return out
}

func TestFramerTerminatorsAndRaw(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []Event
	}{
		{
			name: "lf",
			in:   "event: delta\ndata: a\ndata: b\n\n",
			want: []Event{{Type: "delta", Data: []byte("a\nb"), Raw: []byte("event: delta\ndata: a\ndata: b\n\n")}},
		},
		{
			name: "crlf",
			in:   "event: delta\r\ndata: a\r\ndata: b\r\n\r\n",
			want: []Event{{Type: "delta", Data: []byte("a\nb"), Raw: []byte("event: delta\r\ndata: a\r\ndata: b\r\n\r\n")}},
		},
		{
			name: "bare_cr",
			in:   "event: delta\rdata: a\rdata: b\r\r",
			want: []Event{{Type: "delta", Data: []byte("a\nb"), Raw: []byte("event: delta\rdata: a\rdata: b\r\r")}},
		},
		{
			name: "mixed",
			in:   ": keepalive\r\ndata: one\rdata: two\n\n",
			want: []Event{{Data: []byte("one\ntwo"), Raw: []byte(": keepalive\r\ndata: one\rdata: two\n\n")}},
		},
		{
			name: "bare_cr_then_more_lines",
			in:   "data: a\rdata: b\ndata: c\n\n",
			want: []Event{{Data: []byte("a\nb\nc"), Raw: []byte("data: a\rdata: b\ndata: c\n\n")}},
		},
		{
			name: "no_value_and_comments",
			in:   "data\ndata: x\n: ignored\n\n",
			want: []Event{{Data: []byte("\nx"), Raw: []byte("data\ndata: x\n: ignored\n\n")}},
		},
		{
			name: "trailing_event_without_blank_line",
			in:   "data: a\r\n\r\ndata: tail",
			want: []Event{
				{Data: []byte("a"), Raw: []byte("data: a\r\n\r\n")},
				{Data: []byte("tail"), Raw: []byte("data: tail")},
			},
		},
		{
			name: "comment_only_preamble_is_dropped",
			in:   ": ping\n\ndata: a\n\n",
			want: []Event{{Data: []byte("a"), Raw: []byte("data: a\n\n")}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := collectEvents(t, NewFramer(strings.NewReader(c.in), 1<<20))
			if !equalEvents(got, c.want) {
				t.Fatalf("got %v want %v", summarize(got), summarize(c.want))
			}
		})
	}
}

func TestFramerOversizeLineAndResync(t *testing.T) {
	long := strings.Repeat("x", 100)
	in := "data: " + long + "\n\ndata: ok\n\n"
	f := NewFramer(strings.NewReader(in), 50)
	if _, err := f.Next(); !errors.Is(err, ErrEventTooLarge) {
		t.Fatalf("got %v", err)
	}
	ev, err := f.Next()
	if err != nil || string(ev.Data) != "ok" || string(ev.Raw) != "data: ok\n\n" {
		t.Fatalf("after resync: %+v %v", ev, err)
	}
	if _, err := f.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("want EOF, got %v", err)
	}
}

func TestFramerOversizeAccumulatedAcrossLines(t *testing.T) {
	// Each individual line fits, but the event total exceeds max.
	in := "data: 12345\ndata: 67890\ndata: abcde\n\ndata: ok\n\n"
	f := NewFramer(strings.NewReader(in), 25)
	if _, err := f.Next(); !errors.Is(err, ErrEventTooLarge) {
		t.Fatalf("got %v", err)
	}
	ev, err := f.Next()
	if err != nil || string(ev.Data) != "ok" {
		t.Fatalf("after resync: %+v %v", ev, err)
	}
}

func TestFramerOversizeLineWithoutBlankLine(t *testing.T) {
	// The oversized line runs to EOF without a blank separator; resync drains it.
	in := "data: " + strings.Repeat("x", 200)
	f := NewFramer(strings.NewReader(in), 20)
	if _, err := f.Next(); !errors.Is(err, ErrEventTooLarge) {
		t.Fatalf("got %v", err)
	}
	if _, err := f.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("after resync: %v", err)
	}
}

// TestFramerCRAtBufferBoundary places a terminator's CR at the last byte of
// bufio's internal buffer so the CRLF/bare-CR check must look past the fill.
func TestFramerCRAtBufferBoundary(t *testing.T) {
	const size = 64 << 10
	const head = "data: "
	t.Run("crlf", func(t *testing.T) {
		value := strings.Repeat("x", size-len(head)-1)
		in := head + value + "\r\ndata: b\n\n"
		fs := NewFramer(strings.NewReader(in), 1<<20)
		ev, err := fs.Next()
		if err != nil {
			t.Fatal(err)
		}
		if string(ev.Data) != value+"\nb" {
			t.Fatalf("data len=%d want len=%d", len(ev.Data), len(value)+2)
		}
		if string(ev.Raw) != in {
			t.Fatalf("raw changed: len=%d want %d", len(ev.Raw), len(in))
		}
	})
	t.Run("bare_cr", func(t *testing.T) {
		value := strings.Repeat("x", size-len(head)-1)
		in := head + value + "\rdata: b\n\n"
		fs := NewFramer(strings.NewReader(in), 1<<20)
		ev, err := fs.Next()
		if err != nil {
			t.Fatal(err)
		}
		if string(ev.Data) != value+"\nb" {
			t.Fatalf("data len=%d want len=%d", len(ev.Data), len(value)+2)
		}
		if string(ev.Raw) != in {
			t.Fatalf("raw changed: len=%d want %d", len(ev.Raw), len(in))
		}
	})
}

func TestFramerLongLineAcrossBuffer(t *testing.T) {
	value := strings.Repeat("y", 3*(64<<10))
	in := "data: " + value + "\r\n\r\n"
	fs := NewFramer(strings.NewReader(in), 1<<20)
	ev, err := fs.Next()
	if err != nil {
		t.Fatal(err)
	}
	if string(ev.Data) != value {
		t.Fatalf("data len=%d want %d", len(ev.Data), len(value))
	}
	if string(ev.Raw) != in {
		t.Fatalf("raw changed: len=%d want %d", len(ev.Raw), len(in))
	}
}

// TestFramerLargeStreamAcrossBufferRefills checks that earlier events stay
// intact after later reads refill the bufio buffer.
func TestFramerLargeStreamAcrossBufferRefills(t *testing.T) {
	var in strings.Builder
	var want []string
	for i := 0; i < 500; i++ {
		data := fmt.Sprintf("event %d %s", i, strings.Repeat("z", 200))
		in.WriteString("event: tick\r\ndata: " + data + "\r\n\r\n")
		want = append(want, data)
	}
	fs := NewFramer(strings.NewReader(in.String()), 1<<20)
	var got []Event
	for {
		ev, err := fs.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ev)
	}
	if len(got) != len(want) {
		t.Fatalf("events=%d want %d", len(got), len(want))
	}
	var raws strings.Builder
	for i, ev := range got {
		if ev.Type != "tick" || string(ev.Data) != want[i] {
			t.Fatalf("event %d: type=%q data=%q want %q", i, ev.Type, ev.Data, want[i])
		}
		raws.Write(ev.Raw)
	}
	if raws.String() != in.String() {
		t.Fatal("concatenated Raw differs from input")
	}
}
