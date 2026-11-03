package trace

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeWriter struct {
	mu  sync.Mutex
	got []string
}

type errWriter struct{}

func (errWriter) Write(context.Context, Trace) error { return errors.New("db down") }

func (w *fakeWriter) Write(_ context.Context, t Trace) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.got = append(w.got, t.ID)
	return nil
}

func TestAsyncSinkPersistsQueuedTraces(t *testing.T) {
	w := &fakeWriter{}
	s := NewAsyncSink(w, 8, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()

	s.Write(Trace{ID: "a"})
	s.Write(Trace{ID: "b"})
	cancel()
	<-done

	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.got) != 2 {
		t.Fatalf("want 2 persisted traces, got %v", w.got)
	}
}

func TestAsyncSinkDropsWhenFull(t *testing.T) {
	s := NewAsyncSink(&fakeWriter{}, 1, nil)
	s.Write(Trace{ID: "a"})
	s.Write(Trace{ID: "b"})
	if s.Dropped() != 1 {
		t.Fatalf("want 1 dropped, got %d", s.Dropped())
	}
}

func TestAsyncSinkSurvivesWriterError(t *testing.T) {
	s := NewAsyncSink(errWriter{}, 1, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	go s.Run(ctx)
	s.Write(Trace{ID: "a"})
	<-ctx.Done()
}
