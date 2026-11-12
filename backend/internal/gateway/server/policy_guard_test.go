package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/metrics"
)

type fakeStaleness bool

func (f fakeStaleness) StaleFor(time.Time, time.Duration) bool { return bool(f) }

func TestPolicyGuardFailsClosedOnStaleBundle(t *testing.T) {
	reached := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	})
	reg := metrics.New()
	h := PolicyGuard(fakeStaleness(true), 10*time.Minute, "closed", reg)(next)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code = %d, want 503", rec.Code)
	}
	if reached {
		t.Fatal("stale request must not reach the proxy chain")
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type = %q", got)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"code":"policy_stale"`) || !strings.Contains(body, `"message":"policy_stale"`) {
		t.Fatalf("body = %q", body)
	}
	// The rejection is visible in the metrics exposition.
	metricsRec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(metricsRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(metricsRec.Body.String(), `gateway_requests_total{route="policy_stale",status="503"} 1`) {
		t.Fatalf("metrics body = %s", metricsRec.Body.String())
	}
}

func TestPolicyGuardOpenModePassesThrough(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	h := PolicyGuard(fakeStaleness(true), 10*time.Minute, "open", nil)(next)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	if rec.Code != http.StatusOK || !called {
		t.Fatalf("code = %d, called = %v; open mode must pass through", rec.Code, called)
	}
}

func TestPolicyGuardFreshBundlePassesThrough(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	h := PolicyGuard(fakeStaleness(false), 10*time.Minute, "closed", nil)(next)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	if rec.Code != http.StatusOK || !called {
		t.Fatalf("code = %d, called = %v; a fresh bundle must pass through", rec.Code, called)
	}
}
