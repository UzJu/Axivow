package httptransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/toolgrant"
)

type fakeToolGrantHTTP struct {
	listFn   func(ctx context.Context, orgID string, filter toolgrant.ListFilter) ([]toolgrant.Grant, string, error)
	createFn func(ctx context.Context, orgID, createdBy string, in toolgrant.CreateInput) (toolgrant.Grant, error)
	revokeFn func(ctx context.Context, orgID, grantID string) (toolgrant.Grant, error)
	getFn    func(ctx context.Context, orgID, grantID string) (toolgrant.Grant, error)

	lastFilter  toolgrant.ListFilter
	lastInput   toolgrant.CreateInput
	lastCreated string
}

func (f *fakeToolGrantHTTP) Authorize(context.Context, string, toolgrant.Principal, toolgrant.AuthorizeRequest) (toolgrant.Decision, error) {
	return toolgrant.Decision{}, toolgrant.ErrNotFound
}

func (f *fakeToolGrantHTTP) List(ctx context.Context, orgID string, filter toolgrant.ListFilter) ([]toolgrant.Grant, string, error) {
	f.lastFilter = filter
	if f.listFn != nil {
		return f.listFn(ctx, orgID, filter)
	}
	return nil, "", nil
}

func (f *fakeToolGrantHTTP) Create(ctx context.Context, orgID, createdBy string, in toolgrant.CreateInput) (toolgrant.Grant, error) {
	f.lastInput = in
	f.lastCreated = createdBy
	if f.createFn != nil {
		return f.createFn(ctx, orgID, createdBy, in)
	}
	return toolgrant.Grant{}, toolgrant.ErrNotFound
}

func (f *fakeToolGrantHTTP) CreateFromApproval(context.Context, string, toolgrant.ApprovalGrantInput) (toolgrant.Grant, error) {
	return toolgrant.Grant{}, toolgrant.ErrNotFound
}

func (f *fakeToolGrantHTTP) Get(ctx context.Context, orgID, grantID string) (toolgrant.Grant, error) {
	if f.getFn != nil {
		return f.getFn(ctx, orgID, grantID)
	}
	return toolgrant.Grant{}, toolgrant.ErrNotFound
}

func (f *fakeToolGrantHTTP) Revoke(ctx context.Context, orgID, grantID string) (toolgrant.Grant, error) {
	if f.revokeFn != nil {
		return f.revokeFn(ctx, orgID, grantID)
	}
	return toolgrant.Grant{}, toolgrant.ErrNotFound
}

func newToolGrantServer(svc toolgrant.Service) *server {
	return &server{toolGrants: svc}
}

func toolGrantRequest(method, target, body, role, userID string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.SetPathValue("id", "grant-1")
	p := principal{User: identity.User{ID: userID, OrganizationID: "org-1", Role: role}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

func sampleToolGrant(now time.Time) toolgrant.Grant {
	return toolgrant.Grant{
		ID: "grant-1", OrganizationID: "org-1",
		Principal:      toolgrant.Principal{Type: toolgrant.PrincipalAgent, ID: "install-1"},
		Product:        "claude-code",
		ToolPattern:    "mcp__github__*",
		AllowedActions: []toolgrant.Action{toolgrant.ActionExecute},
		Effect:         toolgrant.EffectAllow,
		Source:         toolgrant.SourcePolicy,
		CreatedBy:      "user-a",
		CreatedAt:      now,
	}
}

func TestToolGrantsRequirePermissions(t *testing.T) {
	svc := &fakeToolGrantHTTP{}
	s := newToolGrantServer(svc)
	handler := s.requirePermission(identity.PermToolsRead, http.HandlerFunc(s.handleListToolGrants))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, toolGrantRequest(http.MethodGet, "/api/v1/tool-grants", "", identity.RoleViewer, "user-v"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d，期望 403: %s", rec.Code, rec.Body.String())
	}

	createHandler := s.requirePermission(identity.PermToolsWrite, http.HandlerFunc(s.handleCreateToolGrant))
	rec = httptest.NewRecorder()
	createHandler.ServeHTTP(rec, toolGrantRequest(http.MethodPost, "/api/v1/tool-grants", `{}`, identity.RoleSecurityAnalyst, "user-a"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("create status = %d，期望 403", rec.Code)
	}
}

func TestCreateToolGrantRejectsUnknownFields(t *testing.T) {
	called := false
	svc := &fakeToolGrantHTTP{createFn: func(context.Context, string, string, toolgrant.CreateInput) (toolgrant.Grant, error) {
		called = true
		return toolgrant.Grant{}, nil
	}}
	s := newToolGrantServer(svc)
	rec := httptest.NewRecorder()
	s.handleCreateToolGrant(rec, toolGrantRequest(http.MethodPost, "/api/v1/tool-grants",
		`{"principal_type":"agent","principal_id":"i","product":"p","tool_pattern":"Read","allowed_actions":["execute"],"bogus":true}`,
		identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusBadRequest || called {
		t.Fatalf("status = %d, called = %v，期望 400 且不调用 service", rec.Code, called)
	}
}

func TestCreateToolGrantMapsInput(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	svc := &fakeToolGrantHTTP{createFn: func(_ context.Context, orgID, createdBy string, in toolgrant.CreateInput) (toolgrant.Grant, error) {
		grant := sampleToolGrant(now)
		grant.OrganizationID = orgID
		grant.CreatedBy = createdBy
		grant.Principal = in.Principal
		grant.ToolPattern = in.ToolPattern
		grant.AllowedActions = in.AllowedActions
		return grant, nil
	}}
	s := newToolGrantServer(svc)
	rec := httptest.NewRecorder()
	s.handleCreateToolGrant(rec, toolGrantRequest(http.MethodPost, "/api/v1/tool-grants",
		`{"principal_type":"agent","principal_id":"install-1","product":"claude-code","tool_pattern":"mcp__github__*","allowed_actions":["execute"],"resource_scope":{"paths":["/workspace/"]},"constraints":{"max_bytes":4096,"approval_required":true},"source":"policy"}`,
		identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.lastCreated != "user-a" || svc.lastInput.Principal.Type != toolgrant.PrincipalAgent ||
		svc.lastInput.Principal.ID != "install-1" || svc.lastInput.Constraints.MaxBytes != 4096 ||
		!svc.lastInput.Constraints.ApprovalRequired || len(svc.lastInput.ResourceScope.Paths) != 1 {
		t.Fatalf("input = %#v, createdBy = %s", svc.lastInput, svc.lastCreated)
	}
	var body toolGrantJSON
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.ID != "grant-1" || body.PrincipalID != "install-1" {
		t.Fatalf("body = %#v", body)
	}
}

func TestRevokeToolGrantIdempotentAndConflict(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	revoked := now.Add(time.Minute)
	calls := 0
	svc := &fakeToolGrantHTTP{revokeFn: func(context.Context, string, string) (toolgrant.Grant, error) {
		calls++
		grant := sampleToolGrant(now)
		grant.RevokedAt = &revoked
		return grant, nil
	}}
	s := newToolGrantServer(svc)
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		s.handleRevokeToolGrant(rec, toolGrantRequest(http.MethodPost, "/api/v1/tool-grants/grant-1/revoke", "", identity.RoleSecurityAdmin, "user-a"))
		if rec.Code != http.StatusOK {
			t.Fatalf("第 %d 次撤销 status = %d: %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if calls != 2 {
		t.Fatalf("revoke calls = %d，期望幂等两次都成功", calls)
	}

	conflict := &fakeToolGrantHTTP{revokeFn: func(context.Context, string, string) (toolgrant.Grant, error) {
		return toolgrant.Grant{}, toolgrant.ErrGrantExpired
	}}
	rec := httptest.NewRecorder()
	newToolGrantServer(conflict).handleRevokeToolGrant(rec,
		toolGrantRequest(http.MethodPost, "/api/v1/tool-grants/grant-1/revoke", "", identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("过期撤销 status = %d，期望 409", rec.Code)
	}

	missing := &fakeToolGrantHTTP{}
	rec = httptest.NewRecorder()
	newToolGrantServer(missing).handleRevokeToolGrant(rec,
		toolGrantRequest(http.MethodPost, "/api/v1/tool-grants/grant-1/revoke", "", identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未知 grant status = %d，期望 404", rec.Code)
	}
}

func TestCreateToolGrantMapsDataClasses(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	svc := &fakeToolGrantHTTP{createFn: func(_ context.Context, orgID, createdBy string, in toolgrant.CreateInput) (toolgrant.Grant, error) {
		grant := sampleToolGrant(now)
		grant.ResourceScope = in.ResourceScope
		return grant, nil
	}}
	s := newToolGrantServer(svc)
	rec := httptest.NewRecorder()
	s.handleCreateToolGrant(rec, toolGrantRequest(http.MethodPost, "/api/v1/tool-grants",
		`{"principal_type":"agent","principal_id":"install-1","product":"claude-code","tool_pattern":"mcp__http__*","allowed_actions":["data:egress"],"resource_scope":{"hosts":["api.example.com"],"data_classes":["credential","source_code"]}}`,
		identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(svc.lastInput.AllowedActions) != 1 || svc.lastInput.AllowedActions[0] != toolgrant.ActionDataEgress {
		t.Fatalf("allowed_actions = %#v", svc.lastInput.AllowedActions)
	}
	if len(svc.lastInput.ResourceScope.DataClasses) != 2 || len(svc.lastInput.ResourceScope.Hosts) != 1 {
		t.Fatalf("resource_scope = %#v", svc.lastInput.ResourceScope)
	}
	var body struct {
		ResourceScope struct {
			DataClasses []string `json:"data_classes"`
		} `json:"resource_scope"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.ResourceScope.DataClasses) != 2 {
		t.Fatalf("响应缺少 data_classes: %s", rec.Body.String())
	}
}

func TestCreateToolGrantRejectsUnknownDataClass(t *testing.T) {
	svc := &fakeToolGrantHTTP{createFn: func(context.Context, string, string, toolgrant.CreateInput) (toolgrant.Grant, error) {
		return toolgrant.Grant{}, fmt.Errorf("%w: data_class 未知", toolgrant.ErrInvalidInput)
	}}
	s := newToolGrantServer(svc)
	rec := httptest.NewRecorder()
	s.handleCreateToolGrant(rec, toolGrantRequest(http.MethodPost, "/api/v1/tool-grants",
		`{"principal_type":"agent","principal_id":"install-1","product":"claude-code","tool_pattern":"read","allowed_actions":["read"],"resource_scope":{"data_classes":["bogus"]}}`,
		identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Fatalf("错误码 = %s", rec.Body.String())
	}
}

func TestListToolGrantsFilterAndValidation(t *testing.T) {
	svc := &fakeToolGrantHTTP{}
	s := newToolGrantServer(svc)
	rec := httptest.NewRecorder()
	s.handleListToolGrants(rec, toolGrantRequest(http.MethodGet,
		"/api/v1/tool-grants?principal_type=agent&active=true&source=policy", "", identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.lastFilter.PrincipalType != toolgrant.PrincipalAgent || !svc.lastFilter.ActiveOnly ||
		svc.lastFilter.Source != toolgrant.SourcePolicy {
		t.Fatalf("filter = %#v", svc.lastFilter)
	}
	rec = httptest.NewRecorder()
	s.handleListToolGrants(rec, toolGrantRequest(http.MethodGet,
		"/api/v1/tool-grants?active=notabool", "", identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 active status = %d，期望 400", rec.Code)
	}
}
