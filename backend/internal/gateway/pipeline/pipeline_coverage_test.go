package pipeline

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

func hasSpan(tr trace.Trace, name, status string) bool {
	for _, s := range tr.Spans {
		if s.Name == name && s.Status == status {
			return true
		}
	}
	return false
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }
func (e errReader) Close() error             { return nil }

// Without request-enforcement rules an unknown protocol is deliberately
// forwarded, but the trace still records that it was not inspected.
func TestNoProtocolMatchForwardedWithoutEnforcement(t *testing.T) {
	in := testInspector(t, "alert")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/unknown/endpoint", phoneBody))
	stopAudit()

	if got != phoneBody {
		t.Fatalf("body = %q, want forwarded", got)
	}
	ev := audits.single(t)
	if ev.Decision != "allow" || ev.Action != "no_protocol_match" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	tc := tr.single(t)
	if !hasSpan(tc, "request_coverage", "no_protocol_match") {
		t.Fatalf("spans = %+v", tc.Spans)
	}
}

// Without enforcement rules a parse failure stays fail-open, but the coverage
// span must make the skipped inspection visible.
func TestParseFailedForwardedWithoutEnforcement(t *testing.T) {
	in := testInspector(t, "alert")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	const body = `{"messages":[`
	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", body))
	stopAudit()

	if got != body {
		t.Fatalf("body = %q, want forwarded", got)
	}
	ev := audits.single(t)
	if ev.Decision != "allow" || ev.Action != "parse_failed" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	tc := tr.single(t)
	if !hasSpan(tc, "request_coverage", "parse_failed") {
		t.Fatalf("spans = %+v", tc.Spans)
	}
}

// Observe mode never enforces: even with block rules, an unparseable request is
// forwarded and only the would-be decision is recorded.
func TestParseFailedObserveModeForwards(t *testing.T) {
	in := testInspector(t, "block")
	in.mode = "observe"
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	const body = `{"messages":[`
	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", body))

	if got != body {
		t.Fatalf("observe mode blocked the request, body = %q", got)
	}
}

// A read error is rejected even when no rules are compiled: a body that could
// not be read cannot be inspected, and forwarding it would be a silent
// pass-through. This is the fifth closed exit outside the task card's four.
func TestReadBodyFailedWithoutCompiledRejected(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, nil)
	called := false
	h := in.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat/completions", nil)
	req.Body = errReader{err: errors.New("read failed")}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if called {
		t.Fatal("unreadable request must not be forwarded")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
}

// A body cut off by http.MaxBytesReader maps to 413, never to an upstream
// error or an uninspected pass-through.
func TestReadBodyTooLargeRejected(t *testing.T) {
	in := testInspector(t, "block")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	called := false
	h := in.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat/completions", nil)
	req.Body = errReader{err: &http.MaxBytesError{Limit: 10}}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	stopAudit()

	if called {
		t.Fatal("too-large request must not be forwarded")
	}
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("code = %d, want 413", rec.Code)
	}
	ev := audits.single(t)
	if ev.Decision != "deny" || ev.Action != "body_too_large" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
}

// The pipeline must pass the runtime response-rule state to the recorder so the
// proxy can decide whether an uninspectable body is a coverage gap.
func TestPipelineRecordsResponseRulesActive(t *testing.T) {
	detectors := []dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
	}
	rules := []inspect.Rule{{ID: "r-resp", Detector: "pii.phone_cn", Direction: "response", Action: "alert"}}
	c, err := inspect.Compile(detectors, rules)
	if err != nil {
		t.Fatal(err)
	}
	in := New(protocol.DefaultRegistry(), 1<<20, "block", nil, nil, nil)
	in.SetCompiled(c)

	seen, active := false, false
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rec, ok := trace.RecorderFromContext(r.Context()); ok {
			seen, active = true, rec.ResponseRulesActive()
		}
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", cleanBody))

	if !seen {
		t.Fatal("pipeline did not expose a recorder to the next handler")
	}
	if !active {
		t.Fatal("response rules were active but recorder reported false")
	}

	// No response rules -> the recorder must report false so the proxy does not
	// emit noise on every response.
	in = testInspector(t, "alert")
	active = true
	seen = false
	h = in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rec, ok := trace.RecorderFromContext(r.Context()); ok {
			seen, active = true, rec.ResponseRulesActive()
		}
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", cleanBody))
	if !seen || active {
		t.Fatalf("without response rules: seen=%v active=%v", seen, active)
	}
}
