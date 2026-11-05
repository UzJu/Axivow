package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

type fakeApprovalMetricsService struct {
	approval.Service
	report   approval.MetricsReport
	err      error
	gotOrgID string
	gotSince time.Time
	calls    int
}

func (f *fakeApprovalMetricsService) RequestMetrics(_ context.Context, orgID string, since time.Time) (approval.MetricsReport, error) {
	f.calls++
	f.gotOrgID = orgID
	f.gotSince = since
	if f.err != nil {
		return approval.MetricsReport{}, f.err
	}
	return f.report, nil
}

func TestApprovalMetricsParsesSinceAndReturnsReport(t *testing.T) {
	ratio := 0.5
	svc := &fakeApprovalMetricsService{report: approval.MetricsReport{
		Pending: 2, Decided: 4, DeniedRatio: &ratio, Groups: []approval.MetricsGroup{},
	}}
	s := &server{approvals: svc}
	rec := httptest.NewRecorder()
	s.handleApprovalMetrics(rec, approvalRequest(http.MethodGet,
		"/api/v1/approval-requests/metrics?since=2026-11-01T00:00:00Z", "",
		identity.RoleSecurityAnalyst, "u1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	want := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if !svc.gotSince.Equal(want) || svc.gotOrgID != "org-1" {
		t.Fatalf("since/org = %s/%s", svc.gotSince, svc.gotOrgID)
	}
	var body approval.MetricsReport
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应 JSON 无效: %v", err)
	}
	if body.Pending != 2 || body.Decided != 4 || body.DeniedRatio == nil || *body.DeniedRatio != 0.5 {
		t.Fatalf("响应 = %#v", body)
	}
}

func TestApprovalMetricsRejectsInvalidSince(t *testing.T) {
	svc := &fakeApprovalMetricsService{}
	s := &server{approvals: svc}
	rec := httptest.NewRecorder()
	s.handleApprovalMetrics(rec, approvalRequest(http.MethodGet,
		"/api/v1/approval-requests/metrics?since=yesterday", "", identity.RoleSecurityAnalyst, "u1"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400", rec.Code)
	}
	if svc.calls != 0 {
		t.Fatalf("非法 since 不应调用服务")
	}
}

func TestApprovalMetricsMapsDomainValidation(t *testing.T) {
	svc := &fakeApprovalMetricsService{err: approval.ErrInvalidInput}
	s := &server{approvals: svc}
	rec := httptest.NewRecorder()
	s.handleApprovalMetrics(rec, approvalRequest(http.MethodGet,
		"/api/v1/approval-requests/metrics?since=2999-01-01T00:00:00Z", "",
		identity.RoleSecurityAnalyst, "u1"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
}

func TestApprovalMetricsUnavailableWithoutCapability(t *testing.T) {
	s := &server{approvals: &fakeApprovalService{}}
	rec := httptest.NewRecorder()
	s.handleApprovalMetrics(rec, approvalRequest(http.MethodGet,
		"/api/v1/approval-requests/metrics", "", identity.RoleSecurityAnalyst, "u1"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d，期望 503", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("错误响应 JSON 无效: %v", err)
	}
	if body.Code != "approval_metrics_unavailable" {
		t.Fatalf("code = %q", body.Code)
	}
}

func TestApprovalMetricsRequiresApprovalsRead(t *testing.T) {
	svc := &fakeApprovalMetricsService{}
	s := &server{approvals: svc}
	handler := s.requirePermission(identity.PermApprovalsRead, http.HandlerFunc(s.handleApprovalMetrics))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, approvalRequest(http.MethodGet,
		"/api/v1/approval-requests/metrics", "", identity.RoleViewer, "u-viewer"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d，期望 403", rec.Code)
	}
	if svc.calls != 0 {
		t.Fatalf("无权限请求不应调用服务")
	}
}
