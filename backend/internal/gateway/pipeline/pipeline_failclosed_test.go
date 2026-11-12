package pipeline

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/gateway/auth"
)

// withAllowedModels binds a key restricted to an explicit model allowlist.
func withAllowedModels(r *http.Request, models ...string) *http.Request {
	return r.WithContext(auth.WithIdentity(r.Context(), auth.Identity{
		TenantID: "tenant-1", AppID: "app-1", KeyID: "key-1", AllowedModels: models,
	}))
}

// assertNotForwarded runs the middleware and fails the test if next was called.
func assertNotForwarded(t *testing.T, in *Inspector, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	h := in.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("request must not be forwarded")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestLargeBodyWithBlockRuleRejected(t *testing.T) {
	in := New(nil, 32, "block", nil, nil, nil)
	in.SetCompiled(compiledPhone(t, "block"))
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	rec := assertNotForwarded(t, in, newRequest("http://gw/v1/chat/completions", phoneBody))
	stopAudit()

	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "body_too_large_for_policy") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	ev := audits.single(t)
	if ev.Decision != "deny" || ev.Action != "rejected_large_body" || ev.HTTPStatus != http.StatusRequestEntityTooLarge {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestLargeBodyWithRedactRuleRejected(t *testing.T) {
	in := New(nil, 32, "block", nil, nil, nil)
	in.SetCompiled(compiledPhone(t, "redact"))
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	rec := assertNotForwarded(t, in, newRequest("http://gw/v1/chat/completions", phoneBody))
	stopAudit()

	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "body_too_large_for_policy") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if ev := audits.single(t); ev.Decision != "deny" || ev.Action != "rejected_large_body" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestLargeBodyAlertOnlyStillForwarded(t *testing.T) {
	in := New(nil, 32, "block", nil, nil, nil)
	in.SetCompiled(compiledPhone(t, "alert"))
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = "forwarded"
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/chat/completions", phoneBody))
	stopAudit()

	if got != "forwarded" {
		t.Fatal("alert-only large body must still be forwarded")
	}
	if ev := audits.single(t); ev.Decision != "allow" || ev.Action != "skipped_large_body" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestNonJSONContentTypeWithBlockRuleRejected(t *testing.T) {
	in := testInspector(t, "block")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	req := newRequest("http://gw/v1/chat/completions", phoneBody)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	rec := assertNotForwarded(t, in, req)
	stopAudit()

	if rec.Code != http.StatusUnsupportedMediaType || !strings.Contains(rec.Body.String(), "unsupported_content_type") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	ev := audits.single(t)
	if ev.Decision != "deny" || ev.Action != "rejected_content_type" || ev.HTTPStatus != http.StatusUnsupportedMediaType {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestAllowedModelsLargeBodyRejectedWithoutRules(t *testing.T) {
	in := New(nil, 32, "block", nil, nil, nil)
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	req := withAllowedModels(newRequest("http://gw/v1/chat/completions", phoneBody), "gpt-4o")
	rec := assertNotForwarded(t, in, req)
	stopAudit()

	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "body_too_large_for_policy") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if ev := audits.single(t); ev.Decision != "deny" || ev.Action != "rejected_large_body" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestAllowedModelsNonJSONRejected(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, nil)
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	req := withAllowedModels(newRequest("http://gw/v1/chat/completions", phoneBody), "gpt-4o")
	req.Header.Set("Content-Type", "text/plain")
	rec := assertNotForwarded(t, in, req)
	stopAudit()

	if rec.Code != http.StatusUnsupportedMediaType || !strings.Contains(rec.Body.String(), "unsupported_content_type") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if ev := audits.single(t); ev.Decision != "deny" || ev.Action != "rejected_content_type" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestAllowedModelsEmptyModelRejected(t *testing.T) {
	in := New(nil, 1<<20, "block", nil, nil, nil)
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	req := withAllowedModels(newRequest("http://gw/v1/chat/completions", `{"messages":[]}`), "gpt-4o")
	rec := assertNotForwarded(t, in, req)
	stopAudit()

	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "model_not_allowed") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	ev := audits.single(t)
	if ev.Decision != "deny" || ev.Action != "model_not_allowed" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestAllowedModelsLargeBodyWithAlertRuleRejected(t *testing.T) {
	in := New(nil, 32, "block", nil, nil, nil)
	in.SetCompiled(compiledPhone(t, "alert"))
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink

	req := withAllowedModels(newRequest("http://gw/v1/chat/completions", phoneBody), "gpt-4o")
	rec := assertNotForwarded(t, in, req)
	stopAudit()

	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "body_too_large_for_policy") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if ev := audits.single(t); ev.Decision != "deny" || ev.Action != "rejected_large_body" {
		t.Fatalf("audit = %+v", ev)
	}
}
