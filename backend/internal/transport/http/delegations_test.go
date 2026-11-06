package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

type fakeDelegationHTTP struct {
	listFn   func(ctx context.Context, orgID string, filter authorization.DelegationListFilter) ([]authorization.Delegation, string, error)
	createFn func(ctx context.Context, orgID, createdBy, actorRole string, in authorization.CreateDelegationInput) (authorization.Delegation, error)
	revokeFn func(ctx context.Context, orgID, delegationID string) (authorization.Delegation, error)

	lastOrg    string
	lastFilter authorization.DelegationListFilter
	lastInput  authorization.CreateDelegationInput
	lastRole   string
}

func (f *fakeDelegationHTTP) Create(ctx context.Context, orgID, createdBy, actorRole string, in authorization.CreateDelegationInput) (authorization.Delegation, error) {
	f.lastOrg = orgID
	f.lastRole = actorRole
	f.lastInput = in
	if f.createFn != nil {
		return f.createFn(ctx, orgID, createdBy, actorRole, in)
	}
	return authorization.Delegation{}, authorization.ErrDelegationNotFound
}

func (f *fakeDelegationHTTP) Get(context.Context, string, string) (authorization.Delegation, error) {
	return authorization.Delegation{}, authorization.ErrDelegationNotFound
}

func (f *fakeDelegationHTTP) List(ctx context.Context, orgID string, filter authorization.DelegationListFilter) ([]authorization.Delegation, string, error) {
	f.lastOrg = orgID
	f.lastFilter = filter
	if f.listFn != nil {
		return f.listFn(ctx, orgID, filter)
	}
	return nil, "", nil
}

func (f *fakeDelegationHTTP) Revoke(ctx context.Context, orgID, delegationID string) (authorization.Delegation, error) {
	if f.revokeFn != nil {
		return f.revokeFn(ctx, orgID, delegationID)
	}
	return authorization.Delegation{}, authorization.ErrDelegationNotFound
}

func (f *fakeDelegationHTTP) Validate(context.Context, authorization.Principal, authorization.Action, authorization.Resource) error {
	return nil
}

func (f *fakeDelegationHTTP) LookupDelegation(context.Context, string, string) (authorization.Delegation, error) {
	return authorization.Delegation{}, authorization.ErrDelegationNotFound
}

func newDelegationServer(svc authorization.DelegationService) *server {
	return &server{delegations: svc}
}

func delegationRequest(method, target, body, role, userID string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.SetPathValue("id", "del-1")
	p := principal{User: identity.User{ID: userID, OrganizationID: "org-1", Role: role}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

func sampleDelegation(now time.Time) authorization.Delegation {
	return authorization.Delegation{
		ID: "del-1", OrganizationID: "org-1", ParentAgentID: "parent-1", ChildAgentID: "child-1",
		Product: "claude-code",
		AllowedActions: []authorization.DelegatedAction{
			authorization.DelegatedAction("tool:execute"), authorization.DelegatedActionDataEgress,
		},
		ResourceScope: authorization.DelegationScope{Paths: []string{"/workspace/"}},
		MaxTTL:        time.Hour,
		CreatedBy:     "user-admin",
		CreatedAt:     now,
		ExpiresAt:     now.Add(time.Hour),
	}
}

func TestAgentDelegationsRequirePermissions(t *testing.T) {
	s := newDelegationServer(&fakeDelegationHTTP{})

	listHandler := s.requirePermission(identity.PermAgentsRead, http.HandlerFunc(s.handleListAgentDelegations))
	rec := httptest.NewRecorder()
	listHandler.ServeHTTP(rec, delegationRequest(http.MethodGet, "/api/v1/agent-delegations", "", identity.RoleViewer, "user-v"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("list status = %d，期望 403", rec.Code)
	}

	createHandler := s.requirePermission(identity.PermAgentsDelegate, http.HandlerFunc(s.handleCreateAgentDelegation))
	rec = httptest.NewRecorder()
	createHandler.ServeHTTP(rec, delegationRequest(http.MethodPost, "/api/v1/agent-delegations", `{}`, identity.RoleSecurityAnalyst, "user-a"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("create status = %d，期望 403", rec.Code)
	}

	// 安全分析员可以读取，但不能委派。
	rec = httptest.NewRecorder()
	listHandler.ServeHTTP(rec, delegationRequest(http.MethodGet, "/api/v1/agent-delegations", "", identity.RoleSecurityAnalyst, "user-a"))
	if rec.Code != http.StatusOK {
		t.Fatalf("analyst list status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCreateAgentDelegationRejectsUnknownFields(t *testing.T) {
	called := false
	svc := &fakeDelegationHTTP{createFn: func(context.Context, string, string, string, authorization.CreateDelegationInput) (authorization.Delegation, error) {
		called = true
		return authorization.Delegation{}, nil
	}}
	s := newDelegationServer(svc)
	rec := httptest.NewRecorder()
	s.handleCreateAgentDelegation(rec, delegationRequest(http.MethodPost, "/api/v1/agent-delegations",
		`{"parent_agent_id":"p","child_agent_id":"c","allowed_actions":["execute"],"ttl_seconds":60,"bogus":true}`,
		identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusBadRequest || called {
		t.Fatalf("status = %d, called = %v，期望 400 且不调用 service", rec.Code, called)
	}
}

func TestCreateAgentDelegationMapsInput(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	svc := &fakeDelegationHTTP{createFn: func(_ context.Context, orgID, createdBy, actorRole string, in authorization.CreateDelegationInput) (authorization.Delegation, error) {
		delegation := sampleDelegation(now)
		delegation.OrganizationID = orgID
		delegation.CreatedBy = createdBy
		delegation.ParentAgentID = in.ParentAgentID
		delegation.ChildAgentID = in.ChildAgentID
		delegation.AllowedActions = in.AllowedActions
		delegation.ResourceScope = in.ResourceScope
		delegation.MaxTTL = in.TTL
		return delegation, nil
	}}
	s := newDelegationServer(svc)
	rec := httptest.NewRecorder()
	s.handleCreateAgentDelegation(rec, delegationRequest(http.MethodPost, "/api/v1/agent-delegations",
		`{"parent_agent_id":"parent-1","child_agent_id":"child-1","product":"claude-code","allowed_actions":["tool:execute","data:egress"],"resource_scope":{"paths":["/workspace/"],"hosts":["api.example.com"],"data_classes":["credential"]},"ttl_seconds":3600,"parent_delegation_id":"del-parent"}`,
		identity.RoleSecurityAdmin, "user-admin"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.lastOrg != "org-1" || svc.lastRole != identity.RoleSecurityAdmin ||
		svc.lastInput.ParentDelegationID != "del-parent" || svc.lastInput.TTL != time.Hour ||
		svc.lastInput.ResourceScope.Paths[0] != "/workspace/" || len(svc.lastInput.AllowedActions) != 2 {
		t.Fatalf("input = %#v, role = %s", svc.lastInput, svc.lastRole)
	}
	var body delegationJSON
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.ID != "del-1" || body.ParentAgentID != "parent-1" || body.MaxTTLSeconds != int64(time.Hour/time.Second) {
		t.Fatalf("body = %#v", body)
	}
}

func TestCreateAgentDelegationRejectsScopeEscalation(t *testing.T) {
	svc := &fakeDelegationHTTP{createFn: func(context.Context, string, string, string, authorization.CreateDelegationInput) (authorization.Delegation, error) {
		return authorization.Delegation{}, authorization.ErrDelegationScopeExceeded
	}}
	s := newDelegationServer(svc)
	rec := httptest.NewRecorder()
	s.handleCreateAgentDelegation(rec, delegationRequest(http.MethodPost, "/api/v1/agent-delegations",
		`{"parent_agent_id":"p","child_agent_id":"c","allowed_actions":["data:egress"],"ttl_seconds":60}`,
		identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "delegation_scope_exceeded") {
		t.Fatalf("status = %d, body = %s，期望 403 delegation_scope_exceeded", rec.Code, rec.Body.String())
	}
}

func TestCreateAgentDelegationRejectsInvalidTTL(t *testing.T) {
	called := false
	svc := &fakeDelegationHTTP{createFn: func(context.Context, string, string, string, authorization.CreateDelegationInput) (authorization.Delegation, error) {
		called = true
		return authorization.Delegation{}, nil
	}}
	s := newDelegationServer(svc)
	for _, body := range []string{
		`{"parent_agent_id":"p","child_agent_id":"c","allowed_actions":["execute"],"ttl_seconds":-1}`,
		`{"parent_agent_id":"p","child_agent_id":"c","allowed_actions":["execute"],"ttl_seconds":99999999999}`,
	} {
		rec := httptest.NewRecorder()
		s.handleCreateAgentDelegation(rec, delegationRequest(http.MethodPost, "/api/v1/agent-delegations", body,
			identity.RoleSecurityAdmin, "user-a"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s status = %d，期望 400", body, rec.Code)
		}
	}
	if called {
		t.Fatal("非法 TTL 不应调用 service")
	}
}

func TestRevokeAgentDelegationErrorsAndIdempotency(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	revoked := now.Add(time.Minute)
	calls := 0
	svc := &fakeDelegationHTTP{revokeFn: func(context.Context, string, string) (authorization.Delegation, error) {
		calls++
		delegation := sampleDelegation(now)
		delegation.RevokedAt = &revoked
		return delegation, nil
	}}
	s := newDelegationServer(svc)
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		s.handleRevokeAgentDelegation(rec, delegationRequest(http.MethodPost, "/api/v1/agent-delegations/del-1/revoke", "", identity.RoleSecurityAdmin, "user-a"))
		if rec.Code != http.StatusOK {
			t.Fatalf("第 %d 次撤销 status = %d: %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if calls != 2 {
		t.Fatalf("revoke calls = %d，期望幂等两次都成功", calls)
	}

	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{name: "已过期", err: authorization.ErrDelegationExpired, want: http.StatusConflict},
		{name: "不存在", err: authorization.ErrDelegationNotFound, want: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failing := &fakeDelegationHTTP{revokeFn: func(context.Context, string, string) (authorization.Delegation, error) {
				return authorization.Delegation{}, tc.err
			}}
			rec := httptest.NewRecorder()
			newDelegationServer(failing).handleRevokeAgentDelegation(rec,
				delegationRequest(http.MethodPost, "/api/v1/agent-delegations/del-1/revoke", "", identity.RoleSecurityAdmin, "user-a"))
			if rec.Code != tc.want {
				t.Fatalf("status = %d，期望 %d", rec.Code, tc.want)
			}
		})
	}
}

func TestListAgentDelegationsFilters(t *testing.T) {
	svc := &fakeDelegationHTTP{}
	s := newDelegationServer(svc)
	rec := httptest.NewRecorder()
	s.handleListAgentDelegations(rec, delegationRequest(http.MethodGet,
		"/api/v1/agent-delegations?parent_agent_id=parent-1&child_agent_id=child-1&active=true",
		"", identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.lastFilter.ParentAgentID != "parent-1" || svc.lastFilter.ChildAgentID != "child-1" || !svc.lastFilter.ActiveOnly {
		t.Fatalf("filter = %#v", svc.lastFilter)
	}
	rec = httptest.NewRecorder()
	s.handleListAgentDelegations(rec, delegationRequest(http.MethodGet,
		"/api/v1/agent-delegations?active=notabool", "", identity.RoleSecurityAdmin, "user-a"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 active status = %d，期望 400", rec.Code)
	}
}
