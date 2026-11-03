package events

import (
	"context"
	"sync"
	"testing"
)

type fakeWriter struct {
	mu  sync.Mutex
	got []Event
	org string
}

func (w *fakeWriter) WriteRuntime(_ context.Context, orgID string, ev Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.org = orgID
	w.got = append(w.got, ev)
	return nil
}

func TestAsyncSinkWritesWithOrganization(t *testing.T) {
	w := &fakeWriter{}
	s := NewAsyncSink(w, "org-1", 8, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()

	s.Write(Event{TraceID: "t1", Categories: []string{"pii.email"}, Decision: "redact"})
	cancel()
	<-done

	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.got) != 1 || w.got[0].TraceID != "t1" || w.org != "org-1" {
		t.Fatalf("wrote %+v org=%q", w.got, w.org)
	}
}
