package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

type fakeIntegrityReporter struct {
	status audit.IntegrityStatus
}

func (f fakeIntegrityReporter) IntegrityStatus() audit.IntegrityStatus { return f.status }

func TestAuditIntegrityReportsUnknownAfterRestart(t *testing.T) {
	s := &server{auditIntegrity: audit.NewIntegrityMonitor()}
	rec := httptest.NewRecorder()
	s.handleAuditIntegrity(rec, ledgerRequest(http.MethodGet, "/api/v1/audit/integrity", nil, identity.RoleSecurityAnalyst))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body audit.IntegrityStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应 JSON 无效: %v", err)
	}
	if body.State != audit.IntegrityUnknown || body.LastCheckedAt != nil || body.LastOK != nil {
		t.Fatalf("重启后状态 = %#v", body)
	}
}

func TestAuditIntegrityReportsFailure(t *testing.T) {
	ok := false
	s := &server{auditIntegrity: fakeIntegrityReporter{status: audit.IntegrityStatus{
		State: audit.IntegrityFailed, LastOK: &ok, Organizations: 3, FailedOrganizations: 1,
		FailureSeq: 42, FailureReason: audit.VerifyReasonHashMismatch,
	}}}
	rec := httptest.NewRecorder()
	s.handleAuditIntegrity(rec, ledgerRequest(http.MethodGet, "/api/v1/audit/integrity", nil, identity.RoleSecurityAnalyst))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body audit.IntegrityStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应 JSON 无效: %v", err)
	}
	if body.State != audit.IntegrityFailed || body.FailureSeq != 42 ||
		body.FailureReason != audit.VerifyReasonHashMismatch || body.Organizations != 3 {
		t.Fatalf("响应 = %#v", body)
	}
}

func TestAuditIntegrityUnavailableWhenNotWired(t *testing.T) {
	s := &server{}
	rec := httptest.NewRecorder()
	s.handleAuditIntegrity(rec, ledgerRequest(http.MethodGet, "/api/v1/audit/integrity", nil, identity.RoleSecurityAnalyst))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d，期望 503", rec.Code)
	}
}

func TestAuditIntegrityRequiresAuditRead(t *testing.T) {
	s := &server{auditIntegrity: audit.NewIntegrityMonitor()}
	handler := s.requirePermission(identity.PermAuditRead, http.HandlerFunc(s.handleAuditIntegrity))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, ledgerRequest(http.MethodGet, "/api/v1/audit/integrity", nil, identity.RoleViewer))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d，期望 403", rec.Code)
	}
}
