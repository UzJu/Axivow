package trace

import (
	"testing"
	"time"
)

func TestStoreQueryAndGet(t *testing.T) {
	s := NewStore()
	now := time.Now()
	s.Write(Trace{ID: "1", AppID: "a", Model: "gpt-5", StartedAt: now})
	s.Write(Trace{ID: "2", AppID: "b", Model: "gpt-5", StartedAt: now.Add(time.Second)})
	got := s.Query(Query{From: now.Add(-time.Minute), To: now.Add(time.Minute), AppID: "a", Limit: 10})
	if len(got) != 1 || got[0].ID != "1" {
		t.Fatalf("query = %+v", got)
	}
	if _, ok := s.Get("2"); !ok {
		t.Fatal("get failed")
	}
}
