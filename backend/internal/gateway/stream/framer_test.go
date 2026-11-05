package stream

import (
	"errors"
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
	f.Fuzz(func(t *testing.T, b []byte) {
		fr := NewFramer(strings.NewReader(string(b)), 1<<20)
		for i := 0; i < 1000; i++ {
			if _, err := fr.Next(); err != nil {
				return
			}
		}
	})
}
