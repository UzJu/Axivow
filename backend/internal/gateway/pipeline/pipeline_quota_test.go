package pipeline

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/quota"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

type settleCall struct {
	keyID    string
	reserved int
	actual   int
}

// fakeLimiter records Settle calls made by the pipeline after the response.
type fakeLimiter struct {
	mu    sync.Mutex
	calls []settleCall
}

func (f *fakeLimiter) Reserve(string, int, time.Time) bool { return true }

func (f *fakeLimiter) Settle(keyID string, reserved, actual int) {
	f.mu.Lock()
	f.calls = append(f.calls, settleCall{keyID: keyID, reserved: reserved, actual: actual})
	f.mu.Unlock()
}

func (f *fakeLimiter) only(t *testing.T) settleCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 1 {
		t.Fatalf("settle calls = %+v", f.calls)
	}
	return f.calls[0]
}

func TestQuotaSettlesWithRecorderTokens(t *testing.T) {
	lim := &fakeLimiter{}
	in := testInspector(t, "redact")

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec, ok := trace.RecorderFromContext(r.Context())
		if !ok {
			t.Fatal("recorder missing from context")
		}
		// Simulate the proxy observing usage from the upstream response.
		rec.SetUsage(30, 20)
		w.WriteHeader(http.StatusOK)
	}))
	req := newRequest("http://gw/v1/chat/completions", phoneBody)
	req = req.WithContext(quota.WithReservation(req.Context(), quota.NewReservation("key-1", 100, lim)))
	h.ServeHTTP(httptest.NewRecorder(), req)

	call := lim.only(t)
	if call.keyID != "key-1" || call.reserved != 100 || call.actual != 50 {
		t.Fatalf("settle = %+v", call)
	}
}

func TestQuotaSettlesZeroWhenUsageUnknown(t *testing.T) {
	lim := &fakeLimiter{}
	in := testInspector(t, "redact")

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := newRequest("http://gw/v1/chat/completions", phoneBody)
	req = req.WithContext(quota.WithReservation(req.Context(), quota.NewReservation("key-2", 40, lim)))
	h.ServeHTTP(httptest.NewRecorder(), req)

	call := lim.only(t)
	if call.keyID != "key-2" || call.reserved != 40 || call.actual != 0 {
		t.Fatalf("settle = %+v", call)
	}
}

func TestQuotaSettlesUnknownUsageWhenBlocked(t *testing.T) {
	lim := &fakeLimiter{}
	in := testInspector(t, "block")

	h := in.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("blocked request must not reach the proxy")
	}))
	req := newRequest("http://gw/v1/chat/completions", phoneBody)
	req = req.WithContext(quota.WithReservation(req.Context(), quota.NewReservation("key-3", 70, lim)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("code = %d", rec.Code)
	}
	call := lim.only(t)
	if call.keyID != "key-3" || call.reserved != 70 || call.actual != 0 {
		t.Fatalf("settle = %+v", call)
	}
}

func TestNoReservationDoesNotSettle(t *testing.T) {
	lim := &fakeLimiter{}
	in := testInspector(t, "redact")

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", phoneBody))

	lim.mu.Lock()
	defer lim.mu.Unlock()
	if len(lim.calls) != 0 {
		t.Fatalf("unexpected settle calls: %+v", lim.calls)
	}
}
