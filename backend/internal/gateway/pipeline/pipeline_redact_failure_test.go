package pipeline

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRedactFailureRejectsAndAudits covers the fail-closed branch: when
// applying redaction edits fails, the request is not forwarded because the
// decision already required masking; the audit event records redact_failed and
// the failure is logged without the request body.
func TestRedactFailureRejectsAndAudits(t *testing.T) {
	in := testInspector(t, "redact")
	var logs bytes.Buffer
	in.log = slog.New(slog.NewTextHandler(&logs, nil))
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	replErr := errors.New("rewrite exploded")
	calls := 0
	in.replaceFields = func([]byte, map[string]string) ([]byte, error) {
		calls++
		return nil, replErr
	}

	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest("http://gw/v1/chat/completions", phoneBody))
	stopAudit()

	if calls != 1 {
		t.Fatalf("replacement calls = %d, want 1", calls)
	}
	// Fail-closed: the original body (still containing the detected value) is
	// never forwarded once redaction was required but could not be applied.
	if got != "" {
		t.Fatalf("forwarded body = %q, want no upstream call", got)
	}
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("code = %d, want 500", rec.Code)
	}

	ev := audits.single(t)
	if ev.Decision != "deny" || ev.Action != "redact_failed" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	if ev.HTTPStatus != http.StatusInternalServerError || ev.Model != "gpt-4o" {
		t.Fatalf("status/model = %d/%q", ev.HTTPStatus, ev.Model)
	}

	// The trace is still emitted, with the detection summary recorded before
	// the redaction attempt.
	tc := tr.single(t)
	if tc.Status != "500" {
		t.Fatalf("trace status = %q", tc.Status)
	}
	if len(tc.Findings) != 1 || tc.Findings[0].Action != "redact" {
		t.Fatalf("trace findings = %+v", tc.Findings)
	}
	if tc.Content != nil {
		t.Fatalf("failed redaction must not capture content: %+v", tc.Content)
	}

	// The failure is logged, but never with the raw request body.
	logged := logs.String()
	if !strings.Contains(logged, "gateway redaction failed") {
		t.Fatalf("missing redaction failure log: %s", logged)
	}
	for _, secret := range []string{"13800138000", "messages", "call "} {
		if strings.Contains(logged, secret) {
			t.Fatalf("log leaked request body content %q: %s", secret, logged)
		}
	}
}
