package pipeline

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
)

func testInspector(t *testing.T, action string) *Inspector {
	t.Helper()
	detectors := []dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}
	rules := []inspect.Rule{{ID: "r1", Detector: "pii.phone_cn", Direction: "request", Action: action}}
	c, err := inspect.Compile(detectors, rules)
	if err != nil {
		t.Fatal(err)
	}
	in := New(protocol.DefaultRegistry(), 1<<20, "block", nil, nil, nil)
	in.SetCompiled(c)
	return in
}

func TestInspectorBlocks(t *testing.T) {
	in := testInspector(t, "block")
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("next must not be called on block")
	})
	h := in.Middleware(next)
	body := `{"messages":[{"role":"user","content":"call 13800138000"}]}`
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestInspectorRedacts(t *testing.T) {
	in := testInspector(t, "redact")
	var got string
	var gotLen int64
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		gotLen = r.ContentLength
		w.WriteHeader(200)
	})
	h := in.Middleware(next)
	body := `{"messages":[{"role":"user","content":"call 13800138000"}]}`
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if strings.Contains(got, "13800138000") {
		t.Fatalf("not redacted: %s", got)
	}
	if !strings.Contains(got, "[[PII_PHONE_CN]]") {
		t.Fatalf("missing placeholder: %s", got)
	}
	if gotLen != int64(len(got)) {
		t.Fatalf("content length = %d, body = %d", gotLen, len(got))
	}
}

func TestInspectorObservePassesThrough(t *testing.T) {
	in := testInspector(t, "redact")
	in.mode = "observe"
	var got string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	})
	h := in.Middleware(next)
	body := `{"messages":[{"role":"user","content":"call 13800138000"}]}`
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got != body {
		t.Fatalf("observe changed body: %s", got)
	}
}
