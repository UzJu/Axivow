package pipeline

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

type captureSink struct {
	traces []trace.Trace
}

func (c *captureSink) Write(t trace.Trace) { c.traces = append(c.traces, t) }

func TestCaptureSamplesCleanRequests(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, slog.Default())
	in.SetCaptureSample("100%")
	sink := &captureSink{}
	in.SetTraceSink(sink)
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
	}))
	body := `{"model":"gpt","messages":[{"role":"user","content":"hello"}]}`
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), req)

	if len(sink.traces) != 1 {
		t.Fatalf("traces = %d", len(sink.traces))
	}
	tr := sink.traces[0]
	if tr.Content == nil || string(tr.Content.Request) != body {
		t.Fatalf("captured content = %+v", tr.Content)
	}
}

func TestCaptureSkipsWhenDisabled(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, slog.Default())
	sink := &captureSink{}
	in.SetTraceSink(sink)
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat/completions", strings.NewReader(`{"model":"gpt"}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if sink.traces[0].Content != nil {
		t.Fatal("content captured with capture disabled")
	}
}

func TestCaptureStoresRedactedBodyAndFindings(t *testing.T) {
	compiled, err := inspect.Compile([]dlp.Detector{
		{Category: "pii.phone", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}, []inspect.Rule{{ID: "req", Detector: "pii.phone", Direction: "request", Action: "redact"}})
	if err != nil {
		t.Fatal(err)
	}
	in := New(nil, 1<<20, "block", nil, nil, slog.Default())
	in.SetCompiled(compiled)
	in.SetCaptureSample("high_risk_only")
	sink := &captureSink{}
	in.SetTraceSink(sink)
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
	}))
	body := `{"model":"gpt","messages":[{"role":"user","content":"call 13800138000"}]}`
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), req)

	tr := sink.traces[0]
	if tr.Content == nil || strings.Contains(string(tr.Content.Request), "13800138000") {
		t.Fatalf("captured request must be redacted: %+v", tr.Content)
	}
	if !strings.Contains(string(tr.Content.Request), "[[PII_PHONE]]") {
		t.Fatalf("captured request missing placeholder: %s", tr.Content.Request)
	}
	if len(tr.Findings) != 1 || tr.Findings[0].Detector != "pii.phone" || tr.Findings[0].Action != "redact" {
		t.Fatalf("findings = %+v", tr.Findings)
	}
}

func TestResponseCaptureOnlyForRedactDecision(t *testing.T) {
	r := trace.NewRecorder(time.Now())
	r.SetCapture(true)
	r.SetDecision("alert")
	r.SetResponseContent([]byte(`raw`))
	if tr := r.Trace("id", "app", "200", time.Now()); tr.Content != nil {
		t.Fatalf("alert response must not be stored: %+v", tr.Content)
	}

	r2 := trace.NewRecorder(time.Now())
	r2.SetCapture(true)
	r2.SetDecision("redact")
	r2.SetResponseContent([]byte(`redacted`))
	if tr := r2.Trace("id", "app", "200", time.Now()); tr.Content == nil || string(tr.Content.Response) != "redacted" {
		t.Fatalf("redact response capture = %+v", tr.Content)
	}
}
