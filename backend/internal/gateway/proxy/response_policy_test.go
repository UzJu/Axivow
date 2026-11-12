package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

var gzipBody = []byte{0x1f, 0x8b, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff}

func newPolicyTestHandler(t *testing.T, upstream http.Handler, opts Options, profile string) http.Handler {
	t.Helper()
	srv := httptest.NewServer(upstream)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	rt, err := routing.New([]routing.Route{{
		Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p", StreamingProfile: profile,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts)
}

func TestResponsePolicyRejectsCompressedJSON(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(gzipBody)
	})
	inspected := false
	opts := Options{ResponsePolicy: true, InspectJSON: func(context.Context, []byte) ([]byte, bool, error) {
		inspected = true
		return nil, false, nil
	}}
	rec := httptest.NewRecorder()
	newPolicyTestHandler(t, upstream, opts, "").ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))

	if inspected {
		t.Fatal("compressed body must not reach the JSON inspector")
	}
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "response_not_inspectable") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestResponsePolicyRejectsCompressedSSE(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(gzipBody)
	})
	opts := Options{ResponsePolicy: true, SSEWrap: func(context.Context, routing.Route, io.Reader) io.ReadCloser {
		t.Fatal("compressed SSE must not be wrapped")
		return nil
	}}
	rec := httptest.NewRecorder()
	newPolicyTestHandler(t, upstream, opts, "").ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))

	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "response_not_inspectable") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestResponsePolicyRejectsOversizedJSON(t *testing.T) {
	body := `{"text":"` + strings.Repeat("a", 64) + `"}`
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, body)
	})
	inspected := false
	opts := Options{ResponsePolicy: true, StrictMax: 16, InspectJSON: func(context.Context, []byte) ([]byte, bool, error) {
		inspected = true
		return nil, false, nil
	}}
	rec := httptest.NewRecorder()
	newPolicyTestHandler(t, upstream, opts, "").ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))

	if inspected {
		t.Fatal("oversized body must not reach the JSON inspector")
	}
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "response_not_inspectable") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestNoResponsePolicyPassesCompressedJSONThrough(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(gzipBody)
	})
	rec := httptest.NewRecorder()
	newPolicyTestHandler(t, upstream, Options{}, "").ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), string(gzipBody)) {
		t.Fatalf("compressed passthrough changed: code=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestNoResponsePolicyPassesOversizedJSONThrough(t *testing.T) {
	body := `{"text":"` + strings.Repeat("a", 64) + `"}`
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, body)
	})
	rec := httptest.NewRecorder()
	newPolicyTestHandler(t, upstream, Options{StrictMax: 16}, "").ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), strings.Repeat("a", 64)) {
		t.Fatalf("oversized passthrough changed: code=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestStrictBlockReturns403BeforeBody(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"text":"upstream-secret"}`)
	})
	opts := Options{ResponsePolicy: true, StrictMax: 1 << 20, Strict: func(body []byte) ([]byte, bool, error) {
		return body, true, nil
	}}
	rec := httptest.NewRecorder()
	newPolicyTestHandler(t, upstream, opts, "strict").ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))

	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "blocked_by_policy") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "upstream-secret") {
		t.Fatalf("upstream body leaked before block: %s", rec.Body.String())
	}
}

func TestStrictNotBlockedRewritesBody(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"text":"call 13800138000"}`)
	})
	opts := Options{ResponsePolicy: true, StrictMax: 1 << 20, Strict: func(body []byte) ([]byte, bool, error) {
		return []byte(strings.ReplaceAll(string(body), "13800138000", "[[PII_PHONE_CN]]")), false, nil
	}}
	rec := httptest.NewRecorder()
	newPolicyTestHandler(t, upstream, opts, "strict").ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))

	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "13800138000") {
		t.Fatalf("strict rewrite missing: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "[[PII_PHONE_CN]]") {
		t.Fatalf("strict rewrite missing placeholder: %s", rec.Body.String())
	}
}

func TestStrictOversizedWithPolicyIsNotInspectable(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"text":"`+strings.Repeat("a", 64)+`"}`)
	})
	opts := Options{ResponsePolicy: true, StrictMax: 16, Strict: func(body []byte) ([]byte, bool, error) {
		t.Fatal("oversized strict body must not be rewritten")
		return nil, false, nil
	}}
	rec := httptest.NewRecorder()
	newPolicyTestHandler(t, upstream, opts, "strict").ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))

	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "response_not_inspectable") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}
