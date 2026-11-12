package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/metrics"
)

func metricsBody(t *testing.T, reg *metrics.Registry) string {
	t.Helper()
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}

func TestConcurrencyLimitRejectsServerBusyAndRecovers(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		w.WriteHeader(http.StatusOK)
	})
	reg := metrics.New()
	h := ConcurrencyLimit(1, reg)(inner)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat", nil))
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first request never reached the handler")
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat", nil))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("over capacity = %d, want 429", rec.Code)
	}
	want := `{"error":{"message":"server_busy","code":"server_busy"}}`
	if rec.Body.String() != want {
		t.Fatalf("body = %q, want %q", rec.Body.String(), want)
	}
	if got := metricsBody(t, reg); !strings.Contains(got, `gateway_requests_total{route="server_busy",status="429"} 1`) {
		t.Fatalf("missing server_busy metric:\n%s", got)
	}

	close(release)
	wg.Wait()

	// The slot must be released by the deferred unlock.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("capacity not released: code=%d", rec.Code)
	}
}

func TestBodyLimitRejectsKnownOversize(t *testing.T) {
	called := false
	inner := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
	reg := metrics.New()
	h := BodyLimit(8, reg)(inner)

	req := httptest.NewRequest(http.MethodPost, "/v1/chat", strings.NewReader(strings.Repeat("a", 64)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body = %d, want 413", rec.Code)
	}
	if rec.Body.String() != `{"error":{"message":"body_too_large","code":"body_too_large"}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if called {
		t.Fatal("oversized body reached the inner handler")
	}
	if got := metricsBody(t, reg); !strings.Contains(got, `gateway_requests_total{route="body_too_large",status="413"} 1`) {
		t.Fatalf("missing body_too_large metric:\n%s", got)
	}
}

func TestBodyLimitMakesUnknownLengthReadFail(t *testing.T) {
	var readErr error
	inner := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, readErr = io.ReadAll(r.Body)
	})
	h := BodyLimit(8, nil)(inner)

	req := httptest.NewRequest(http.MethodPost, "/v1/chat", strings.NewReader(strings.Repeat("a", 64)))
	req.ContentLength = -1 // chunked/unknown length bypasses the header check
	h.ServeHTTP(httptest.NewRecorder(), req)

	var maxErr *http.MaxBytesError
	if !errors.As(readErr, &maxErr) {
		t.Fatalf("read error = %v, want *http.MaxBytesError", readErr)
	}
}

func TestHTTPServerTimeouts(t *testing.T) {
	cfg := config.Config{Limits: config.Limits{
		ServerReadTimeout: config.Duration(25 * time.Second),
		ServerIdleTimeout: config.Duration(90 * time.Second),
	}}
	srv := New(cfg, http.NotFoundHandler(), nil).httpServer(context.Background())
	if srv.ReadTimeout != 25*time.Second {
		t.Fatalf("ReadTimeout = %s, want 25s", srv.ReadTimeout)
	}
	if srv.IdleTimeout != 90*time.Second {
		t.Fatalf("IdleTimeout = %s, want 90s", srv.IdleTimeout)
	}
	if srv.ReadHeaderTimeout != readHeaderTimeout {
		t.Fatalf("ReadHeaderTimeout = %s, want %s", srv.ReadHeaderTimeout, readHeaderTimeout)
	}
	if srv.WriteTimeout != 0 {
		t.Fatalf("WriteTimeout = %s, SSE streams must not be bounded", srv.WriteTimeout)
	}

	// Zero config keeps bounded defaults for directly constructed servers.
	srv = New(config.Config{}, http.NotFoundHandler(), slog.Default()).httpServer(context.Background())
	if srv.ReadTimeout != defaultReadTimeout || srv.IdleTimeout != defaultIdleTimeout {
		t.Fatalf("defaults = read %s / idle %s", srv.ReadTimeout, srv.IdleTimeout)
	}
}
