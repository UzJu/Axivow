package events

import (
	"context"
	"sync"
	"testing"
)

type fakeWriter struct {
	mu  sync.Mutex
	got []Event
}

func (w *fakeWriter) Write(_ context.Context, ev Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.got = append(w.got, ev)
	return nil
}

func TestAsyncSinkPersistsQueuedEvents(t *testing.T) {
	w := &fakeWriter{}
	s := NewAsyncSink(w, 8, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()

	s.Write(Event{TraceID: "t1", Categories: []string{"pii.email"}, Decision: "redact"})
	cancel()
	<-done

	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.got) != 1 || w.got[0].TraceID != "t1" {
		t.Fatalf("wrote %+v", w.got)
	}
}

func TestAsyncSinkDropsWhenFull(t *testing.T) {
	s := NewAsyncSink(&fakeWriter{}, 1, nil)
	s.Write(Event{TraceID: "a"})
	s.Write(Event{TraceID: "b"})
	if s.Dropped() != 1 {
		t.Fatalf("want 1 dropped, got %d", s.Dropped())
	}
}
