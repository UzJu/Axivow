package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

func TestPassthroughPreservesRequestAndStreams(t *testing.T) {
	var gotPath, gotBody string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		fmt.Fprint(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, err := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1/chat"}, Provider: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	h := Handler(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}))

	req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat?x=1", strings.NewReader(`{"a":1}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if gotPath != "/v1/chat?x=1" {
		t.Fatalf("path = %s", gotPath)
	}
	if gotBody != `{"a":1}` {
		t.Fatalf("body = %s", gotBody)
	}
	if !strings.Contains(rec.Body.String(), "data: [DONE]") {
		t.Fatalf("stream broken: %s", rec.Body.String())
	}
}

func TestUnknownRoute404(t *testing.T) {
	rt, _ := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p"}})
	called := false
	h := Handler(rt, func(string) (*url.URL, bool) { called = true; return nil, true }, NewTransport(config.Timeouts{}, config.Limits{}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://gw.local/other", nil))
	if rec.Code != 404 || called {
		t.Fatalf("code=%d called=%v", rec.Code, called)
	}
}

func TestUnknownProvider502(t *testing.T) {
	rt, _ := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "missing"}})
	h := Handler(rt, func(string) (*url.URL, bool) { return nil, false }, NewTransport(config.Timeouts{}, config.Limits{}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://gw.local/v1/chat", nil))
	if rec.Code != 502 {
		t.Fatalf("code = %d", rec.Code)
	}
}

func TestUpstreamTimeout504(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(200)
	}))
	defer slow.Close()
	u, _ := url.Parse(slow.URL)
	rt, _ := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p"}})
	tr := NewTransport(config.Timeouts{UpstreamResponseHeader: config.Duration(30 * time.Millisecond)}, config.Limits{})
	h := Handler(rt, func(string) (*url.URL, bool) { return u, true }, tr)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://gw.local/v1/chat", nil))
	if rec.Code != 504 && rec.Code != 502 {
		t.Fatalf("code = %d", rec.Code)
	}
}

func TestCredentialInjectionReplacesClientKey(t *testing.T) {
	var gotAuth, gotKey string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotKey = r.Header.Get("x-api-key")
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, _ := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p"}})
	opts := Options{Credential: func(_ context.Context, providerID string) (string, string, error) {
		if providerID != "p" {
			t.Fatalf("provider = %s", providerID)
		}
		return "x-api-key", "provider-secret", nil
	}}
	h := HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts)
	req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil)
	req.Header.Set("Authorization", "Bearer client-key")
	req.Header.Set("x-api-key", "client-key")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if gotAuth != "" || gotKey != "provider-secret" {
		t.Fatalf("auth=%q key=%q", gotAuth, gotKey)
	}
}

func TestCredentialFailureFailsClosed(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream must not be called without a credential")
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, _ := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p"}})
	opts := Options{Credential: func(context.Context, string) (string, string, error) {
		return "", "", errors.New("vault down")
	}}
	h := HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code = %d", rec.Code)
	}
}

func TestBlockedJSONResponseReturns403(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		fmt.Fprint(w, `{"text":"secret"}`)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, _ := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p"}})
	opts := Options{InspectJSON: func(context.Context, []byte) ([]byte, bool, error) {
		return []byte(`{"text":"[[BLOCKED]]"}`), true, nil
	}}
	h := HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "blocked_by_policy") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRewriteStripsClientAcceptEncoding(t *testing.T) {
	var gotEncoding string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEncoding = r.Header.Get("Accept-Encoding")
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, _ := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p"}})
	h := Handler(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}))
	req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if gotEncoding != "" {
		t.Fatalf("Accept-Encoding leaked upstream: %q", gotEncoding)
	}
}

func TestPassthroughRouteKeepsClientCredential(t *testing.T) {
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, _ := routing.New([]routing.Route{{
		Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p",
		AuthMode: routing.AuthModePassthrough,
	}})
	called := false
	opts := Options{Credential: func(context.Context, string) (string, string, error) {
		called = true
		return "Authorization", "provider-secret", nil
	}}
	h := HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts)
	req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil)
	req.Header.Set("Authorization", "Bearer client-upstream-key")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if called {
		t.Fatal("credential resolver must not run for passthrough routes")
	}
	if gotAuth != "Bearer client-upstream-key" {
		t.Fatalf("client header not preserved: %q", gotAuth)
	}
}

// countingMatcher counts Match calls so tests can assert the handler reuses
// a route already placed in the request context by routing.Middleware.
type countingMatcher struct {
	route routing.Route
	ok    bool
	calls int
}

func (m *countingMatcher) Match(host, path string) (routing.Route, bool) {
	m.calls++
	return m.route, m.ok
}

func TestHandlerReusesContextRoute(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(200)
		_, _ = io.WriteString(w, "body")
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)

	route := routing.Route{
		Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p",
		StreamingProfile: "strict",
	}
	// ok=false proves the route comes from the context, not from Match.
	m := &countingMatcher{ok: false}
	strictCalled := false
	opts := Options{Strict: func(body []byte) ([]byte, bool, error) {
		strictCalled = true
		return append(body, '!'), false, nil
	}}
	h := HandlerWithOptions(m, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts)

	req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil)
	req = req.WithContext(routing.WithRoute(req.Context(), route))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if m.calls != 0 {
		t.Fatalf("router.Match called %d times, want 0 when the route is in context", m.calls)
	}
	if gotPath != "/v1/chat" {
		t.Fatalf("upstream path = %q", gotPath)
	}
	// ModifyResponse reads routeKey, so a strict rewrite proves the handler
	// republished the reused route in the request context.
	if !strictCalled || rec.Body.String() != "body!" {
		t.Fatalf("strict profile not applied from context route: called=%v body=%q", strictCalled, rec.Body.String())
	}
}

func TestHandlerFallsBackToMatcherWithoutContextRoute(t *testing.T) {
	var hit bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)

	m := &countingMatcher{ok: true, route: routing.Route{
		Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p",
	}}
	h := Handler(m, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil))

	if m.calls != 1 {
		t.Fatalf("router.Match called %d times, want 1 fallback", m.calls)
	}
	if rec.Code != http.StatusOK || !hit {
		t.Fatalf("fallback route not forwarded: code=%d hit=%v", rec.Code, hit)
	}
}

func TestContextPassthroughRouteStillSkipsCredential(t *testing.T) {
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)

	route := routing.Route{
		Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p",
		AuthMode: routing.AuthModePassthrough,
	}
	m := &countingMatcher{ok: false}
	called := false
	opts := Options{Credential: func(context.Context, string) (string, string, error) {
		called = true
		return "Authorization", "provider-secret", nil
	}}
	h := HandlerWithOptions(m, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts)

	req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat", nil)
	req.Header.Set("Authorization", "Bearer client-key")
	req = req.WithContext(routing.WithRoute(req.Context(), route))
	h.ServeHTTP(httptest.NewRecorder(), req)

	if m.calls != 0 || called {
		t.Fatalf("match=%d credential=%v, want both false/0", m.calls, called)
	}
	if gotAuth != "Bearer client-key" {
		t.Fatalf("client credential not preserved: %q", gotAuth)
	}
}

// TestHandlerObserveOnlyStreamIsByteIdentical drives the real proxy chain with
// observe-only rules: the client must receive the upstream SSE bytes verbatim
// while the observer still sees every event.
func TestHandlerObserveOnlyStreamIsByteIdentical(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, openAIStreamFixture)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, err := routing.New([]routing.Route{{
		Hosts: []string{"gw.local"}, Paths: []string{"/v1/chat/completions"}, Provider: "p", Protocol: "openai",
	}})
	if err != nil {
		t.Fatal(err)
	}
	c := observeOnlyCompiled(t)
	observed := 0
	opts := Options{SSEWrap: func(_ context.Context, _ routing.Route, body io.Reader) io.ReadCloser {
		return OpenAISSERewriter(body, c, 1<<20, func([]byte) { observed++ })
	}}
	h := HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), opts)

	req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat/completions", strings.NewReader(`{"model":"gpt","stream":true}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != openAIStreamFixture {
		t.Fatalf("client bytes differ from upstream:\ngot  %q\nwant %q", rec.Body.String(), openAIStreamFixture)
	}
	if observed != 2 {
		t.Fatalf("observer saw %d JSON events, want 2", observed)
	}
}
