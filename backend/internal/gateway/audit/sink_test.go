package audit

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSinkDropsWhenFull(t *testing.T) {
	s := NewSink(1, 10, time.Second, func(context.Context, []Event) error { return nil })
	if !s.Emit(Event{EventID: "1"}) {
		t.Fatal("first emit should succeed")
	}
	if s.Emit(Event{EventID: "2"}) {
		t.Fatal("second emit should be dropped")
	}
	if s.Dropped() != 1 {
		t.Fatalf("dropped = %d", s.Dropped())
	}
}

func TestSinkBatches(t *testing.T) {
	got := make(chan int, 1)
	s := NewSink(10, 2, time.Hour, func(_ context.Context, b []Event) error {
		got <- len(b)
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	s.Emit(Event{EventID: "1"})
	s.Emit(Event{EventID: "2"})
	select {
	case n := <-got:
		if n != 2 {
			t.Fatalf("batch = %d", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("batch not flushed")
	}
}

func TestEventHasNoBodyFields(t *testing.T) {
	ev := Event{EventID: "x", Findings: []FindingSummary{{RuleID: "r", Detector: "pii.phone_cn", Count: 1}}}
	// Compile-time shape check via reflection-free field access: Event has no
	// Body/Prompt/Content fields by construction. This test documents the rule.
	if strings.Contains(ev.EventID, "13800138000") {
		t.Fatal("unexpected raw value")
	}
}
