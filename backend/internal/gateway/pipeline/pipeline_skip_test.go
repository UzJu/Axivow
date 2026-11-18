package pipeline

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSkippedLargeBodyIsForwardedAndAudited(t *testing.T) {
	in := New(nil, 32, "block", nil, nil, nil)
	in.SetCompiled(compiledPhone(t, "alert"))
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
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", phoneBody))
	stopAudit()

	if got != phoneBody {
		t.Fatalf("large body was not forwarded intact: %q", got)
	}
	ev := audits.single(t)
	if ev.Decision != "allow" || ev.Action != "skipped_large_body" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	if ev.HTTPStatus != http.StatusOK {
		t.Fatalf("http_status = %d", ev.HTTPStatus)
	}
	if ev.Model != "" || ev.Protocol != "" {
		t.Fatalf("large body should not be parsed: model=%q protocol=%q", ev.Model, ev.Protocol)
	}
	if tc := tr.single(t); tc.Model != "" || tc.Status != "200" {
		t.Fatalf("trace = %+v", tc)
	}
}

func TestSkippedContentTypeIsForwarded(t *testing.T) {
	in := testInspector(t, "alert")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	req := newRequest("http://gw/v1/chat/completions", phoneBody)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	h.ServeHTTP(httptest.NewRecorder(), req)
	stopAudit()

	if got != phoneBody {
		t.Fatalf("non-JSON body was not forwarded intact: %q", got)
	}
	ev := audits.single(t)
	if ev.Decision != "allow" || ev.Action != "skipped_content_type" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
}

func TestNoProtocolMatchRejectedWithRequestRules(t *testing.T) {
	in := testInspector(t, "block")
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
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest("http://gw/unknown/endpoint", phoneBody))
	stopAudit()

	// Request-direction block rules are active, so an unknown protocol must be
	// rejected instead of forwarded uninspected.
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("code = %d, want 415", rec.Code)
	}
	if got != "" {
		t.Fatalf("rejected request reached upstream with body %q", got)
	}
	ev := audits.single(t)
	if ev.Decision != "deny" || ev.Action != "no_protocol_match" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	// No extractor matched, so protocol stays empty, but the audit event and
	// trace both carry the parsed model.
	if ev.Model != "gpt-4o" || ev.Protocol != "" || ev.HTTPStatus != http.StatusUnsupportedMediaType {
		t.Fatalf("event = %+v", ev)
	}
	tc := tr.single(t)
	if tc.Status != "415" {
		t.Fatalf("trace = %+v", tc)
	}
	if !hasSpan(tc, "request_coverage", "no_protocol_match") {
		t.Fatalf("spans = %+v", tc.Spans)
	}
}

func TestParseFailedRejectedWithRequestRules(t *testing.T) {
	in := testInspector(t, "block")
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
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest("http://gw/v1/chat/completions", body))
	stopAudit()

	// The body cannot be parsed, so active request rules cannot be applied; the
	// request is rejected instead of forwarded.
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
	if got != "" {
		t.Fatalf("rejected request reached upstream with body %q", got)
	}
	ev := audits.single(t)
	if ev.Decision != "deny" || ev.Action != "parse_failed" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	tc := tr.single(t)
	if tc.Status != "400" {
		t.Fatalf("trace status = %q", tc.Status)
	}
	if !hasSpan(tc, "inspect", "parse_failed") || !hasSpan(tc, "request_coverage", "parse_failed") {
		t.Fatalf("spans = %+v", tc.Spans)
	}
}

type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func (errReadCloser) Close() error             { return nil }

func TestReadBodyFailedRejected(t *testing.T) {
	in := testInspector(t, "block")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	called := false
	h := in.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	req := httptest.NewRequest(http.MethodPost, "http://gw/v1/chat/completions", nil)
	req.Body = errReadCloser{}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	stopAudit()

	if called {
		t.Fatal("unreadable request must not be forwarded")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
	ev := audits.single(t)
	if ev.Decision != "deny" || ev.Action != "read_body_failed" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	tc := tr.single(t)
	if tc.Status != "400" {
		t.Fatalf("trace status = %q", tc.Status)
	}
	if !hasSpan(tc, "request_coverage", "read_body_failed") {
		t.Fatalf("spans = %+v", tc.Spans)
	}
}

func TestNoCompiledWritesTraceWithSession(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, nil)
	if in.Compiled() != nil {
		t.Fatal("Compiled() = non-nil without SetCompiled")
	}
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
	h.ServeHTTP(httptest.NewRecorder(), withTestIdentity(newRequest("http://gw/v1/chat/completions", phoneBody)))
	stopAudit()

	if got != phoneBody {
		t.Fatalf("body = %q", got)
	}
	ev := audits.single(t)
	if ev.Decision != "allow" || ev.Action != "no_rules" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	if ev.Protocol != "openai" || ev.Model != "gpt-4o" || ev.AppID != "app-1" || ev.KeyID != "key-1" {
		t.Fatalf("event = %+v", ev)
	}
	tc := tr.single(t)
	if tc.Model != "gpt-4o" || tc.SessionID != "sess-1" || tc.AppID != "app-1" || tc.Status != "200" {
		t.Fatalf("trace = %+v", tc)
	}
	if len(tc.Spans) != 1 || tc.Spans[0].Status != "ok" {
		t.Fatalf("spans = %+v", tc.Spans)
	}
}

func TestSessionFallsBackToUserField(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, nil)
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	body := `{"model":"m","user":"u-9","messages":[]}`
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", body))

	tc := tr.single(t)
	if tc.SessionID != "u-9" {
		t.Fatalf("session = %q", tc.SessionID)
	}
}

func TestGeneratedRequestIDWhenHeaderMissing(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, nil)
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", cleanBody))
	stopAudit()

	ev := audits.single(t)
	if ev.EventID == "" || ev.EventID != ev.RequestID {
		t.Fatalf("event ids = %q/%q", ev.EventID, ev.RequestID)
	}
	if tc := tr.single(t); tc.ID == "" {
		t.Fatal("trace id is empty")
	}
}

func TestStatusWriterSupportsFlushAndUnwrap(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, nil)
	var flushed bool
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
			flushed = true
		}
		uw := w.(interface{ Unwrap() http.ResponseWriter })
		if uw.Unwrap() == nil {
			t.Error("Unwrap returned nil")
		}
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest("http://gw/v1/chat/completions", cleanBody))
	if !flushed {
		t.Fatal("status writer hid http.Flusher")
	}
	if !rec.Flushed {
		t.Fatal("underlying recorder was not flushed")
	}
	if rec.Code != http.StatusNoContent {
		t.Fatalf("code = %d", rec.Code)
	}
}
