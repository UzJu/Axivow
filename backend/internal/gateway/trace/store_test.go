package trace

import (
	"encoding/base64"
	"errors"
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

func TestCursorRoundTrip(t *testing.T) {
	at := time.Date(2026, 11, 4, 12, 30, 45, 123456000, time.UTC)
	cursor := EncodeCursor(at, "req-1")
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		t.Fatal(err)
	}
	if want := at.Format(time.RFC3339Nano) + "|req-1"; string(raw) != want {
		t.Fatalf("cursor payload = %q, want %q", raw, want)
	}
	gotAt, gotID, err := DecodeCursor(cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !gotAt.Equal(at) || gotID != "req-1" {
		t.Fatalf("decoded = %v %q", gotAt, gotID)
	}
}

func TestCursorRejectsMalformedInput(t *testing.T) {
	for _, cursor := range []string{
		"",
		"!!!",
		base64.RawURLEncoding.EncodeToString([]byte("no-separator")),
		base64.RawURLEncoding.EncodeToString([]byte("not-a-time|id")),
		base64.RawURLEncoding.EncodeToString([]byte("2026-11-04T00:00:00Z|")),
	} {
		if _, _, err := DecodeCursor(cursor); !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("cursor %q error = %v, want ErrInvalidCursor", cursor, err)
		}
	}
}

func TestStoreIsBounded(t *testing.T) {
	s := NewStore()
	for i := 0; i < maxStoreSize+25; i++ {
		s.Write(Trace{ID: string(rune('a'+i%26)) + string(rune(i))})
	}
	s.mu.RLock()
	n := len(s.traces)
	s.mu.RUnlock()
	if n != maxStoreSize {
		t.Fatalf("store size = %d, want %d", n, maxStoreSize)
	}
}
