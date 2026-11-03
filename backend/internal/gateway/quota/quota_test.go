package quota

import (
	"testing"
	"time"
)

func TestManagerRPM(t *testing.T) {
	m := NewManager(60, 1_000_000)
	now := time.Now()
	for i := 0; i < 60; i++ {
		if !m.Reserve("k1", 1, now) {
			t.Fatalf("burst request %d rejected", i)
		}
	}
	if m.Reserve("k1", 1, now) {
		t.Fatal("request beyond burst should be rejected")
	}
	if !m.Reserve("k1", 1, now.Add(time.Second)) {
		t.Fatal("token should refill after one second")
	}
	if !m.Reserve("k2", 1, now) {
		t.Fatal("other keys must have their own bucket")
	}
}

func TestManagerTPMAndSettle(t *testing.T) {
	m := NewManager(600, 100)
	now := time.Now()
	if !m.Reserve("k", 80, now) {
		t.Fatal("80 tokens should fit")
	}
	if m.Reserve("k", 30, now) {
		t.Fatal("30 more tokens exceed the bucket")
	}
	m.Settle("k", 80, 50)
	if !m.Reserve("k", 30, now) {
		t.Fatal("refunded tokens should be reusable")
	}
}

func TestEstimateTokens(t *testing.T) {
	if EstimateTokens(0) != 1 || EstimateTokens(400) != 100 {
		t.Fatalf("estimate = %d %d", EstimateTokens(0), EstimateTokens(400))
	}
}

func TestExtractUsage(t *testing.T) {
	if u, ok := ExtractUsage("openai", []byte(`{"usage":{"prompt_tokens":7,"completion_tokens":9,"total_tokens":16}}`)); !ok || u.Total != 16 || u.Source != "actual" {
		t.Fatalf("openai usage = %+v %v", u, ok)
	}
	if u, ok := ExtractUsage("anthropic", []byte(`{"type":"message_start","message":{"usage":{"input_tokens":11}}}`)); !ok || u.Input != 11 {
		t.Fatalf("anthropic start = %+v %v", u, ok)
	}
	if u, ok := ExtractUsage("anthropic", []byte(`{"type":"message_delta","usage":{"output_tokens":5}}`)); !ok || u.Output != 5 {
		t.Fatalf("anthropic delta = %+v %v", u, ok)
	}
	if _, ok := ExtractUsage("openai", []byte(`{"choices":[]}`)); ok {
		t.Fatal("no usage must report false")
	}
}
