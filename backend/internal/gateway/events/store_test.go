package events

import (
	"testing"
	"time"
)

func TestStoreList(t *testing.T) {
	s := NewStore()
	s.Write(Event{TraceID: "t1", Categories: []string{"pii.phone_cn"}, Decision: "redact", ObservedAt: time.Now()})
	got := s.List("gateway", 10)
	if len(got) != 1 || got[0].TraceID != "t1" {
		t.Fatalf("got %+v", got)
	}
}
