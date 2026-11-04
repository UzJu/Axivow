package capture

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
)

type memSink struct {
	mu   sync.Mutex
	got  []Payload
	emit []audit.Event
}

func (m *memSink) Write(_ context.Context, p Payload) error {
	m.mu.Lock()
	m.got = append(m.got, p)
	m.mu.Unlock()
	return nil
}

func (m *memSink) Emit(ev audit.Event) bool {
	m.mu.Lock()
	m.emit = append(m.emit, ev)
	m.mu.Unlock()
	return true
}

func TestMiddlewareCapturesVerbatimAndAuditsFallback(t *testing.T) {
	sink := &memSink{}
	h := Middleware(sink, 1024, sink.Emit, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("X-Test", "1")
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat?x=1", strings.NewReader(`{"q":"hi"}`))
	req.Header.Set("X-Request-Id", "req-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if len(sink.got) != 1 {
		t.Fatalf("captures = %d", len(sink.got))
	}
	p := sink.got[0]
	if p.RequestID != "req-1" || !strings.Contains(p.Request, "POST /v1/chat?x=1") || !strings.Contains(p.Request, `{"q":"hi"}`) {
		t.Fatalf("request = %q", p.Request)
	}
	if !strings.Contains(p.Response, "201") || !strings.Contains(p.Response, `{"ok":true}`) || !strings.Contains(p.Response, "X-Test: 1") {
		t.Fatalf("response = %q", p.Response)
	}
	if len(sink.emit) != 1 || sink.emit[0].HTTPStatus != 201 || sink.emit[0].Action != "request_logged" {
		t.Fatalf("fallback audit = %+v", sink.emit)
	}
}

func TestMiddlewareMarksAuditedToAvoidDuplicate(t *testing.T) {
	sink := &memSink{}
	h := Middleware(sink, 1024, sink.Emit, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		MarkAudited(r.Context())
		w.WriteHeader(200)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://gw/x", nil))
	if len(sink.emit) != 0 {
		t.Fatalf("duplicate audit emitted: %+v", sink.emit)
	}
}

func TestMiddlewareTruncatesBodies(t *testing.T) {
	sink := &memSink{}
	h := Middleware(sink, 4, sink.Emit, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte("0123456789"))
	}))
	req := httptest.NewRequest(http.MethodPost, "http://gw/x", strings.NewReader("abcdefghij"))
	h.ServeHTTP(httptest.NewRecorder(), req)
	p := sink.got[0]
	if !p.Truncated {
		t.Fatal("expected truncation flag")
	}
	if strings.Contains(p.Request, "abcdefghij") || strings.Count(p.Response, "0123456789") > 0 {
		t.Fatalf("bodies not truncated: req=%q resp=%q", p.Request, p.Response)
	}
}
