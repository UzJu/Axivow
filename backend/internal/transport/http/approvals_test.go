package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

type fakeApprovalService struct {
	listFn     func(ctx context.Context, orgID string, filter approval.ListFilter) ([]approval.Request, string, error)
	createFn   func(ctx context.Context, orgID, requestedBy string, in approval.CreateInput) (approval.Request, error)
	approveFn  func(ctx context.Context, orgID, requestID, approverID, approverRole, reason string, ttl time.Duration) (approval.Request, approval.Grant, error)
	denyFn     func(ctx context.Context, orgID, requestID, approverID, approverRole, reason string) (approval.Request, error)
	revokeFn   func(ctx context.Context, orgID, grantID, revokedBy, revokedByRole, reason string) (approval.Grant, error)
	validateFn func(ctx context.Context, orgID, grantID, paramsHash string) (approval.Grant, error)
	consumeFn  func(ctx context.Context, orgID, grantID, paramsHash string) (approval.Grant, error)
	getFn      func(ctx context.Context, orgID, requestID string) (approval.Request, error)

	lastFilter approval.ListFilter
	lastTTL    time.Duration
}

func (f *fakeApprovalService) CreateRequest(ctx context.Context, orgID, requestedBy string, in approval.CreateInput) (approval.Request, error) {
	if f.createFn != nil {
		return f.createFn(ctx, orgID, requestedBy, in)
	}
	return approval.Request{}, approval.ErrNotFound
}

func (f *fakeApprovalService) GetRequest(ctx context.Context, orgID, requestID string) (approval.Request, error) {
	if f.getFn != nil {
		return f.getFn(ctx, orgID, requestID)
	}
	return approval.Request{}, approval.ErrNotFound
}

func (f *fakeApprovalService) ListRequests(ctx context.Context, orgID string, filter approval.ListFilter) ([]approval.Request, string, error) {
	f.lastFilter = filter
	if f.listFn != nil {
		return f.listFn(ctx, orgID, filter)
	}
	return nil, "", nil
}

func (f *fakeApprovalService) Approve(ctx context.Context, orgID, requestID, approverID, approverRole, reason string, ttl time.Duration) (approval.Request, approval.Grant, error) {
	f.lastTTL = ttl
	if f.approveFn != nil {
		return f.approveFn(ctx, orgID, requestID, approverID, approverRole, reason, ttl)
	}
	return approval.Request{}, approval.Grant{}, approval.ErrNotFound
}

func (f *fakeApprovalService) Deny(ctx context.Context, orgID, requestID, approverID, approverRole, reason string) (approval.Request, error) {
	if f.denyFn != nil {
		return f.denyFn(ctx, orgID, requestID, approverID, approverRole, reason)
	}
	return approval.Request{}, approval.ErrNotFound
}

func (f *fakeApprovalService) RevokeGrant(ctx context.Context, orgID, grantID, revokedBy, revokedByRole, reason string) (approval.Grant, error) {
	if f.revokeFn != nil {
		return f.revokeFn(ctx, orgID, grantID, revokedBy, revokedByRole, reason)
	}
	return approval.Grant{}, approval.ErrNotFound
}

func (f *fakeApprovalService) ValidateGrant(ctx context.Context, orgID, grantID, paramsHash string) (approval.Grant, error) {
	if f.validateFn != nil {
		return f.validateFn(ctx, orgID, grantID, paramsHash)
	}
	return approval.Grant{}, approval.ErrNotFound
}

func (f *fakeApprovalService) ConsumeGrant(ctx context.Context, orgID, grantID, paramsHash string) (approval.Grant, error) {
	if f.consumeFn != nil {
		return f.consumeFn(ctx, orgID, grantID, paramsHash)
	}
	return approval.Grant{}, approval.ErrNotFound
}

func newApprovalServer(svc approval.Service) *server {
	return &server{approvals: svc}
}

func approvalRequest(method, target, body, role, userID string) *http.Request {
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	req.SetPathValue("id", "req-1")
	p := principal{User: identity.User{ID: userID, OrganizationID: "org-1", Role: role}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

func sampleApprovedRequest() (approval.Request, approval.Grant) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	decided := now
	grant := approval.Grant{
		ID: "grant-1", RequestID: "req-1", OrganizationID: "org-1",
		ApprovedBy: "user-b", ParamsHash: "hash-1",
		GrantedAt: now, ExpiresAt: now.Add(15 * time.Minute),
	}
	return approval.Request{
		ID: "req-1", OrganizationID: "org-1", Action: "runtime:kill_session",
		TargetType: "session", TargetID: "s1", ParamsHash: "hash-1",
		RequestedBy: "user-a", RequiredApprovals: 1, Status: approval.StatusApproved,
		ExpiresAt: now.Add(time.Hour), DecidedAt: &decided, CreatedAt: now,
		Grants: []approval.Grant{grant},
	}, grant
}

func TestApproveRequiresApprovalsGrantPermission(t *testing.T) {
	svc := &fakeApprovalService{}
	s := newApprovalServer(svc)
	handler := s.requirePermission(identity.PermApprovalsGrant, http.HandlerFunc(s.handleApproveApprovalRequest))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, approvalRequest(http.MethodPost, "/api/v1/approval-requests/req-1/approve", `{"reason":"同意"}`, identity.RoleViewer, "user-v"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d，期望 403: %s", rec.Code, rec.Body.String())
	}
}

func TestApproveRejectsUnknownFields(t *testing.T) {
	called := false
	svc := &fakeApprovalService{approveFn: func(context.Context, string, string, string, string, string, time.Duration) (approval.Request, approval.Grant, error) {
		called = true
		return approval.Request{}, approval.Grant{}, nil
	}}
	s := newApprovalServer(svc)
	req := approvalRequest(http.MethodPost, "/api/v1/approval-requests/req-1/approve", `{"reason":"同意","bogus":1}`, identity.RoleSecurityAdmin, "user-b")
	rec := httptest.NewRecorder()
	s.handleApproveApprovalRequest(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
	if called {
		t.Fatalf("未知字段请求不应调用服务")
	}
}

func TestApproveReturnsGrant(t *testing.T) {
	req, grant := sampleApprovedRequest()
	svc := &fakeApprovalService{approveFn: func(context.Context, string, string, string, string, string, time.Duration) (approval.Request, approval.Grant, error) {
		return req, grant, nil
	}}
	s := newApprovalServer(svc)
	rec := httptest.NewRecorder()
	s.handleApproveApprovalRequest(rec, approvalRequest(http.MethodPost, "/api/v1/approval-requests/req-1/approve", `{"reason":"同意","ttl_seconds":900}`, identity.RoleSecurityAdmin, "user-b"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body approvalRequestJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应 JSON 无效: %v", err)
	}
	if body.Status != string(approval.StatusApproved) || len(body.Grants) != 1 || body.Grants[0].ID != "grant-1" {
		t.Fatalf("响应 = %#v", body)
	}
	if body.Grants[0].ApprovedBy != "user-b" {
		t.Fatalf("approved_by = %s", body.Grants[0].ApprovedBy)
	}
	if svc.lastTTL != 15*time.Minute {
		t.Fatalf("ttl = %s，期望 15m", svc.lastTTL)
	}
}

func TestRevokeGrantIdempotentAndConflict(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	revoked := now
	svc := &fakeApprovalService{revokeFn: func(context.Context, string, string, string, string, string) (approval.Grant, error) {
		return approval.Grant{ID: "grant-1", RequestID: "req-1", OrganizationID: "org-1", ApprovedBy: "user-b", ParamsHash: "hash-1", GrantedAt: now, ExpiresAt: now.Add(15 * time.Minute), RevokedAt: &revoked, Reason: "撤销"}, nil
	}}
	s := newApprovalServer(svc)
	rec := httptest.NewRecorder()
	s.handleRevokeApprovalGrant(rec, approvalRequest(http.MethodPost, "/api/v1/approval-grants/grant-1/revoke", `{"reason":"撤销"}`, identity.RoleSecurityAdmin, "user-c"))
	if rec.Code != http.StatusOK {
		t.Fatalf("重复撤销 status = %d: %s", rec.Code, rec.Body.String())
	}
	var body approvalGrantJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应 JSON 无效: %v", err)
	}
	if body.ID != "grant-1" || body.RevokedAt == nil || body.RevokeReason != "撤销" {
		t.Fatalf("撤销响应 = %#v", body)
	}

	svc.revokeFn = func(context.Context, string, string, string, string, string) (approval.Grant, error) {
		return approval.Grant{}, approval.ErrGrantConsumed
	}
	rec = httptest.NewRecorder()
	s.handleRevokeApprovalGrant(rec, approvalRequest(http.MethodPost, "/api/v1/approval-grants/grant-1/revoke", `{"reason":"撤销"}`, identity.RoleSecurityAdmin, "user-c"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("已消费 grant status = %d，期望 409: %s", rec.Code, rec.Body.String())
	}
	var errBody errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
		t.Fatalf("错误响应 JSON 无效: %v", err)
	}
	if errBody.Code != "grant_consumed" {
		t.Fatalf("错误码 = %s，期望 grant_consumed", errBody.Code)
	}
}

func TestDenyMapsDomainErrors(t *testing.T) {
	svc := &fakeApprovalService{denyFn: func(context.Context, string, string, string, string, string) (approval.Request, error) {
		return approval.Request{}, approval.ErrAlreadyDecided
	}}
	s := newApprovalServer(svc)
	rec := httptest.NewRecorder()
	s.handleDenyApprovalRequest(rec, approvalRequest(http.MethodPost, "/api/v1/approval-requests/req-1/deny", `{"reason":"拒绝"}`, identity.RoleSecurityAdmin, "user-b"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d，期望 409: %s", rec.Code, rec.Body.String())
	}
}

func TestListApprovalRequestsScopesRequester(t *testing.T) {
	svc := &fakeApprovalService{listFn: func(_ context.Context, _ string, _ approval.ListFilter) ([]approval.Request, string, error) {
		return []approval.Request{}, "", nil
	}}
	s := newApprovalServer(svc)
	rec := httptest.NewRecorder()
	// security_analyst 有 approvals:read 但没有 approvals:grant。
	s.handleListApprovalRequests(rec, approvalRequest(http.MethodGet, "/api/v1/approval-requests?requested_by=someone-else", "", identity.RoleSecurityAnalyst, "user-a"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.lastFilter.RequestedBy != "user-a" {
		t.Fatalf("requested_by = %q，期望被收窄为本人", svc.lastFilter.RequestedBy)
	}
}

func TestListApprovalRequestsInvalidStatus(t *testing.T) {
	s := newApprovalServer(&fakeApprovalService{})
	rec := httptest.NewRecorder()
	s.handleListApprovalRequests(rec, approvalRequest(http.MethodGet, "/api/v1/approval-requests?status=bogus", "", identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400", rec.Code)
	}
}

func TestCreateApprovalRequestDefaultsAndErrors(t *testing.T) {
	var got approval.CreateInput
	svc := &fakeApprovalService{createFn: func(_ context.Context, orgID, requestedBy string, in approval.CreateInput) (approval.Request, error) {
		got = in
		if orgID != "org-1" || requestedBy != "user-a" {
			t.Fatalf("org/requester = %s/%s", orgID, requestedBy)
		}
		if in.ExpiresIn != time.Hour {
			t.Fatalf("expires_in = %s，期望 1h", in.ExpiresIn)
		}
		return approval.Request{ID: "req-new", OrganizationID: orgID, Action: in.Action, TargetType: in.TargetType, TargetID: in.TargetID, ParamsHash: in.ParamsHash, RequestedBy: requestedBy, RequiredApprovals: 1, Status: approval.StatusPending, ExpiresAt: time.Now(), CreatedAt: time.Now()}, nil
	}}
	s := newApprovalServer(svc)
	body := `{"action":"runtime:kill_session","target_type":"session","target_id":"s1","params_hash":"hash-1","reason":"申请","expires_in_seconds":3600}`
	rec := httptest.NewRecorder()
	s.handleCreateApprovalRequest(rec, approvalRequest(http.MethodPost, "/api/v1/approval-requests", body, identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got.Action != "runtime:kill_session" || got.ParamsHash != "hash-1" {
		t.Fatalf("CreateInput = %#v", got)
	}

	svc.createFn = func(context.Context, string, string, approval.CreateInput) (approval.Request, error) {
		return approval.Request{}, approval.ErrDuplicatePending
	}
	rec = httptest.NewRecorder()
	s.handleCreateApprovalRequest(rec, approvalRequest(http.MethodPost, "/api/v1/approval-requests", body, identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("重复申请 status = %d，期望 409", rec.Code)
	}
	var errBody errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
		t.Fatalf("错误响应 JSON 无效: %v", err)
	}
	if errBody.Code != "approval_exists" {
		t.Fatalf("错误码 = %s", errBody.Code)
	}
}
