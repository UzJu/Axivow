package quota

import (
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	l := New(60)
	now := time.Now()
	if !l.Allow(now) {
		t.Fatal("first request should pass")
	}
	// Burst is 60; consume the rest of the burst.
	for i := 0; i < 59; i++ {
		if !l.Allow(now) {
			t.Fatalf("burst request %d rejected", i)
		}
	}
	if l.Allow(now) {
		t.Fatal("request beyond burst should be rejected")
	}
	if !l.Allow(now.Add(time.Second)) {
		t.Fatal("token should refill after one second")
	}
}
