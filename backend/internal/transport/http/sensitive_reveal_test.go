package httptransport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type revealStore struct {
	runtime.Store
	event runtime.SensitiveEvent
	err   error
}

func (s revealStore) GetSensitiveEvent(context.Context, string, string) (runtime.SensitiveEvent, error) {
	return s.event, s.err
}

func newRevealRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sensitive-events/evt-1/reveal", strings.NewReader(body))
	req.SetPathValue("eventID", "evt-1")
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "user-1", OrganizationID: "org-1",
	}}))
}

func TestRevealSensitiveOriginalSuccess(t *testing.T) {
	ident := &recordingIdentity{}
	srv := &server{runtime: revealStore{event: runtime.SensitiveEvent{
		Detections: []runtime.SensitiveDetection{{
			Category: "pii.email", Field: "prompt", Count: 1, Original: "alice@example.com",
		}},
	}}, identity: ident}
	rec := httptest.NewRecorder()
	srv.handleRevealSensitiveOriginal(rec, newRevealRequest(`{"field":"prompt","category":"pii.email"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if !strings.Contains(rec.Body.String(), "alice@example.com") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if len(ident.records) != 1 || ident.records[0].Action != "sensitive_event.reveal" ||
		ident.records[0].Result != "success" {
		t.Fatalf("审计记录异常: %+v", ident.records)
	}
	if !strings.Contains(rec.Body.String(), "truncated") {
		t.Fatalf("响应缺少 truncated: %s", rec.Body.String())
	}
}

func TestRevealSensitiveOriginalFailsClosedWithoutAudit(t *testing.T) {
	srv := &server{runtime: revealStore{event: runtime.SensitiveEvent{
		Detections: []runtime.SensitiveDetection{{
			Category: "pii.email", Field: "prompt", Count: 1, Original: "alice@example.com",
		}},
	}}}
	rec := httptest.NewRecorder()
	srv.handleRevealSensitiveOriginal(rec, newRevealRequest(`{"field":"prompt","category":"pii.email"}`))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "alice@example.com") {
		t.Fatalf("审计不可用时不应返回原文: %s", rec.Body.String())
	}
}

func TestRevealSensitiveOriginalNoSample(t *testing.T) {
	srv := &server{runtime: revealStore{event: runtime.SensitiveEvent{
		Detections: []runtime.SensitiveDetection{{Category: "pii.email", Field: "prompt", Count: 1}},
	}}}
	rec := httptest.NewRecorder()
	srv.handleRevealSensitiveOriginal(rec, newRevealRequest(`{"field":"prompt","category":"pii.email"}`))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestRevealSensitiveOriginalNotFound(t *testing.T) {
	srv := &server{runtime: revealStore{err: runtime.ErrNotFound}}
	rec := httptest.NewRecorder()
	srv.handleRevealSensitiveOriginal(rec, newRevealRequest(`{"field":"prompt","category":"pii.email"}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestRevealSensitiveOriginalRejectsUnknownField(t *testing.T) {
	srv := &server{runtime: revealStore{}}
	rec := httptest.NewRecorder()
	srv.handleRevealSensitiveOriginal(rec, newRevealRequest(`{"field":"prompt","category":"pii.email","extra":true}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSensitiveEventJSONOmitsOriginal(t *testing.T) {
	event := runtime.SensitiveEvent{
		EventID: "evt-1",
		Detections: []runtime.SensitiveDetection{{
			Category: "pii.email", Field: "prompt", Count: 1, Original: "alice@example.com", Truncated: true,
		}},
	}
	data := encodeJSON(t, event)
	if strings.Contains(data, "alice@example.com") || strings.Contains(data, "original") {
		t.Fatalf("列表序列化泄露原文: %s", data)
	}
}

func encodeJSON(t *testing.T, v any) string {
	t.Helper()
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, v)
	return rec.Body.String()
}
