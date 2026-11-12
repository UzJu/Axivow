package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

func TestNewTransportUsesConfiguredUpstreamIdle(t *testing.T) {
	tr := NewTransport(config.Timeouts{UpstreamIdle: config.Duration(42 * time.Second)}, config.Limits{})
	if tr.IdleConnTimeout != 42*time.Second {
		t.Fatalf("IdleConnTimeout = %s, want 42s", tr.IdleConnTimeout)
	}
	// Zero config keeps a bounded default instead of disabling reaping.
	tr = NewTransport(config.Timeouts{}, config.Limits{})
	if tr.IdleConnTimeout != defaultUpstreamIdle {
		t.Fatalf("default IdleConnTimeout = %s, want %s", tr.IdleConnTimeout, defaultUpstreamIdle)
	}
}

func TestStrictCapacityRejectedBeforeBody(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"upstream-secret"}`)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, err := routing.New([]routing.Route{{
		Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p", StreamingProfile: "strict",
	}})
	if err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	opts := Options{
		StrictMax: 1 << 20,
		StrictSem: make(chan struct{}, 1),
		Strict: func(body []byte) ([]byte, bool, error) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			return body, false, nil
		},
	}
	h := HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts)

	var wg sync.WaitGroup
	var first *httptest.ResponseRecorder
	wg.Add(1)
	go func() {
		defer wg.Done()
		first = httptest.NewRecorder()
		h.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "http://gw.local/v1/chat", nil))
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first strict request never acquired capacity")
	}

	second := httptest.NewRecorder()
	h.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "http://gw.local/v1/chat", nil))
	if second.Code != http.StatusServiceUnavailable || !strings.Contains(second.Body.String(), "strict_capacity_exceeded") {
		t.Fatalf("saturated strict: code=%d body=%s", second.Code, second.Body.String())
	}
	if strings.Contains(second.Body.String(), "upstream-secret") {
		t.Fatalf("upstream body leaked on capacity rejection: %s", second.Body.String())
	}

	close(release)
	wg.Wait()
	if first.Code != http.StatusOK || !strings.Contains(first.Body.String(), "upstream-secret") {
		t.Fatalf("first strict request: code=%d body=%s", first.Code, first.Body.String())
	}

	// Capacity is released after the buffered response completes.
	third := httptest.NewRecorder()
	h.ServeHTTP(third, httptest.NewRequest(http.MethodGet, "http://gw.local/v1/chat", nil))
	if third.Code != http.StatusOK {
		t.Fatalf("strict capacity not released: code=%d body=%s", third.Code, third.Body.String())
	}
}

func TestJSONMaxIsIndependentFromStrictMax(t *testing.T) {
	body := `{"text":"` + strings.Repeat("a", 64) + `"}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, err := routing.New([]routing.Route{{
		Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p",
	}})
	if err != nil {
		t.Fatal(err)
	}
	inspected := false
	opts := Options{
		// A small strict buffer must not shrink the non-streaming JSON limit.
		StrictMax: 16,
		JSONMax:   1 << 20,
		InspectJSON: func(_ context.Context, in []byte) ([]byte, bool, error) {
			inspected = true
			return in, false, nil
		},
	}
	h := HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))

	if !inspected || rec.Code != http.StatusOK {
		t.Fatalf("JSONMax not applied: inspected=%v code=%d body=%s", inspected, rec.Code, rec.Body.String())
	}
}

func TestOversizedRequestBodyMapsTo413(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, err := routing.New([]routing.Route{{
		Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p",
	}})
	if err != nil {
		t.Fatal(err)
	}
	h := HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), Options{})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", strings.NewReader(strings.Repeat("a", 64)))
	// Mimic the server BodyLimit middleware: unknown length plus a hard cap.
	req.Body = http.MaxBytesReader(rec, req.Body, 8)
	req.ContentLength = -1
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "body_too_large") {
		t.Fatalf("oversized body: code=%d body=%s", rec.Code, rec.Body.String())
	}
}
