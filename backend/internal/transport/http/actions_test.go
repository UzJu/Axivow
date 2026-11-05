package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type fakeActionRuntimeStore struct {
	runtime.Store

	actions map[string]runtime.Action
	events  map[string][]runtime.ActionEvent
	seq     int
}

func newFakeActionRuntimeStore() *fakeActionRuntimeStore {
	return &fakeActionRuntimeStore{actions: map[string]runtime.Action{}, events: map[string][]runtime.ActionEvent{}}
}

func (s *fakeActionRuntimeStore) CreateAction(_ context.Context, orgID string, action runtime.Action) (runtime.Action, error) {
	s.seq++
	action.ID = "act-1"
	action.OrganizationID = orgID
	action.CreatedAt = action.CreatedAt.UTC()
	s.actions[action.ID] = action
	return action, nil
}

func (s *fakeActionRuntimeStore) GetAction(_ context.Context, orgID, actionID string) (runtime.Action, error) {
	action, ok := s.actions[actionID]
	if !ok || action.OrganizationID != orgID {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return action, nil
}

func (s *fakeActionRuntimeStore) ListActions(_ context.Context, orgID, _ string, _ int) ([]runtime.Action, string, error) {
	out := make([]runtime.Action, 0, len(s.actions))
	for _, action := range s.actions {
		if action.OrganizationID == orgID {
			out = append(out, action)
		}
	}
	return out, "", nil
}

func (s *fakeActionRuntimeStore) ListActionEvents(_ context.Context, orgID, actionID string) ([]runtime.ActionEvent, error) {
	if action, ok := s.actions[actionID]; !ok || action.OrganizationID != orgID {
		return nil, runtime.ErrNotFound
	}
	return s.events[actionID], nil
}

func (s *fakeActionRuntimeStore) TransitionAction(_ context.Context, orgID, actionID string, from, to runtime.ActionStatus, actorType, actorID, reason string, _ map[string]any) (runtime.Action, error) {
	action, err := s.GetAction(context.Background(), orgID, actionID)
	if err != nil {
		return runtime.Action{}, err
	}
	if !runtime.CanTransitionAction(action.Type, action.Status, to) {
		return runtime.Action{}, runtime.ErrInvalidActionTransition
	}
	action.Status = to
	action.Reason = reason
	s.actions[actionID] = action
	return action, nil
}

type fakeHTTPAuthLookups struct {
	endpoints map[string]authorization.EndpointInfo
	actions   map[string]authorization.ActionInfo
}

func (l *fakeHTTPAuthLookups) LookupEndpoint(_ context.Context, endpointID string) (authorization.EndpointInfo, error) {
	info, ok := l.endpoints[endpointID]
	if !ok {
		return authorization.EndpointInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func (l *fakeHTTPAuthLookups) LookupInstallation(context.Context, string) (authorization.InstallationInfo, error) {
	return authorization.InstallationInfo{}, authorization.ErrNotFound
}

func (l *fakeHTTPAuthLookups) LookupSession(context.Context, string) (authorization.SessionInfo, error) {
	return authorization.SessionInfo{}, authorization.ErrNotFound
}

func (l *fakeHTTPAuthLookups) LookupAction(_ context.Context, actionID string) (authorization.ActionInfo, error) {
	info, ok := l.actions[actionID]
	if !ok {
		return authorization.ActionInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func newActionHTTPServer(caps map[string]string) (*server, *fakeActionRuntimeStore, *fakeApprovalService) {
	store := newFakeActionRuntimeStore()
	lookups := &fakeHTTPAuthLookups{
		endpoints: map[string]authorization.EndpointInfo{
			"ep-1": {OrgID: "org-1", Capabilities: caps},
		},
		actions: map[string]authorization.ActionInfo{
			"act-1": {OrgID: "org-1", TargetType: authorization.ResourceEndpoint, TargetID: "ep-1"},
		},
	}
	evaluator := authorization.NewEvaluator(lookups, lookups, lookups)
	approvals := &fakeApprovalService{}
	service := runtime.NewActionService(store, evaluator, approvals)
	return &server{actions: service}, store, approvals
}

func actionHTTPRequest(method, target, body, role string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.SetPathValue("id", "act-1")
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1", Role: role}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

func TestCreateActionRequiresActionsIssuePermission(t *testing.T) {
	s, _, _ := newActionHTTPServer(map[string]string{"agent:scan": "supported"})
	handler := s.requirePermission(identity.PermActionsIssue, http.HandlerFunc(s.handleActionCreate))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, actionHTTPRequest(http.MethodPost, "/api/v1/actions", `{"action":"scan"}`, identity.RoleViewer))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d，期望 403", rec.Code)
	}
}

func TestCreateActionRejectsUnknownFields(t *testing.T) {
	s, store, _ := newActionHTTPServer(map[string]string{"agent:scan": "supported"})
	body := `{"action":"scan","target_type":"endpoint","target_id":"ep-1","reason":"scan","idempotency_key":"k1","bogus":true}`
	rec := httptest.NewRecorder()
	s.handleActionCreate(rec, actionHTTPRequest(http.MethodPost, "/api/v1/actions", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
	if len(store.actions) != 0 {
		t.Fatal("未知字段请求不应创建 action")
	}
}

func TestCreateActionApprovalRequiredReturns202(t *testing.T) {
	s, store, approvals := newActionHTTPServer(map[string]string{"os:process:enumerate": "supported"})
	approvals.createFn = func(_ context.Context, orgID, requestedBy string, in approval.CreateInput) (approval.Request, error) {
		return approval.Request{
			ID: "req-1", OrganizationID: orgID, Action: in.Action,
			TargetType: in.TargetType, TargetID: in.TargetID,
			ParamsHash: in.ParamsHash, IntentHash: in.IntentHash,
			RequestedBy: requestedBy, RequiredApprovals: in.RequiredApprovals,
			Status: approval.StatusPending,
		}, nil
	}
	body := `{"action":"kill_switch","target_type":"endpoint","target_id":"ep-1","reason":"隔离","idempotency_key":"k-kill"}`
	rec := httptest.NewRecorder()
	s.handleActionCreate(rec, actionHTTPRequest(http.MethodPost, "/api/v1/actions", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Action struct {
			State             string `json:"state"`
			ApprovalRequestID string `json:"approval_request_id"`
		} `json:"action"`
		ApprovalRequest *struct {
			ID string `json:"id"`
		} `json:"approval_request"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Action.State != "pending_approval" {
		t.Fatalf("state = %q，期望 pending_approval", resp.Action.State)
	}
	if resp.ApprovalRequest == nil || resp.ApprovalRequest.ID != "req-1" {
		t.Fatalf("approval_request = %+v", resp.ApprovalRequest)
	}
	if resp.Action.ApprovalRequestID != "req-1" {
		t.Fatalf("approval_request_id = %q", resp.Action.ApprovalRequestID)
	}
	created, ok := store.actions["act-1"]
	if !ok || created.Status != runtime.ActionPendingApproval {
		t.Fatalf("持久化动作 = %+v", created)
	}
}

func TestCreateActionDeniedReturns403(t *testing.T) {
	s, store, _ := newActionHTTPServer(map[string]string{"agent:scan": "unsupported"})
	body := `{"action":"scan","target_type":"endpoint","target_id":"ep-1","reason":"scan","idempotency_key":"k1"}`
	rec := httptest.NewRecorder()
	s.handleActionCreate(rec, actionHTTPRequest(http.MethodPost, "/api/v1/actions", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d，期望 403: %s", rec.Code, rec.Body.String())
	}
	if len(store.actions) != 0 {
		t.Fatal("deny 不应创建 action")
	}
}

func TestCancelTerminalActionReturns409(t *testing.T) {
	s, store, _ := newActionHTTPServer(map[string]string{"agent:scan": "supported"})
	store.actions["act-1"] = runtime.Action{
		ID: "act-1", OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
		TargetID: "ep-1", Status: runtime.ActionSucceeded,
	}
	rec := httptest.NewRecorder()
	s.handleActionCancel(rec, actionHTTPRequest(http.MethodPost, "/api/v1/actions/act-1/cancel", `{"reason":"误报"}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d，期望 409: %s", rec.Code, rec.Body.String())
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if body.Code != "action_terminal" {
		t.Fatalf("code = %q，期望 action_terminal", body.Code)
	}
}

func TestRecoverActionCreatesCommandNotDatabaseRecovery(t *testing.T) {
	s, store, _ := newActionHTTPServer(map[string]string{})
	store.actions["act-0"] = runtime.Action{
		ID: "act-0", OrganizationID: "org-1", Type: "kill_switch", TargetType: "endpoint",
		TargetID: "ep-1", Status: runtime.ActionSucceeded,
	}
	s.actions = runtime.NewActionService(store, newRecoverTestEvaluator(), &fakeApprovalService{
		createFn: func(_ context.Context, orgID, requestedBy string, in approval.CreateInput) (approval.Request, error) {
			return approval.Request{
				ID: "req-rec", OrganizationID: orgID, Action: in.Action,
				TargetType: in.TargetType, TargetID: in.TargetID,
				ParamsHash: in.ParamsHash, IntentHash: in.IntentHash,
				RequestedBy: requestedBy, RequiredApprovals: in.RequiredApprovals,
				Status: approval.StatusPending,
			}, nil
		},
	})

	req := actionHTTPRequest(http.MethodPost, "/api/v1/actions/act-0/recover",
		`{"reason":"恢复端点","idempotency_key":"idem-recover-1"}`, identity.RoleSecurityAdmin)
	req.SetPathValue("id", "act-0")
	rec := httptest.NewRecorder()
	s.handleRecoverAction(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Action struct {
			ID         string            `json:"id"`
			Action     string            `json:"action"`
			TargetType string            `json:"target_type"`
			TargetID   string            `json:"target_id"`
			State      string            `json:"state"`
			Parameters map[string]string `json:"parameters"`
		} `json:"action"`
		ApprovalRequest *struct {
			ID string `json:"id"`
		} `json:"approval_request"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Action.Action != "recover" || resp.Action.TargetType != "endpoint" || resp.Action.TargetID != "ep-1" {
		t.Fatalf("response action = %+v，期望 recover/endpoint/ep-1", resp.Action)
	}
	if resp.Action.State != "pending_approval" {
		t.Fatalf("state = %q，期望 pending_approval", resp.Action.State)
	}
	if resp.ApprovalRequest == nil || resp.ApprovalRequest.ID == "" {
		t.Fatalf("approval_request = %+v，期望返回审批申请", resp.ApprovalRequest)
	}
	if resp.Action.Parameters["original_action_id"] != "act-0" {
		t.Fatalf("parameters = %+v", resp.Action.Parameters)
	}

	original := store.actions["act-0"]
	if original.Status != runtime.ActionRecoveryRequested {
		t.Fatalf("原动作状态 = %s，期望 recovery_requested，不得直接 recovered", original.Status)
	}
	if original.Status == runtime.ActionRecovered {
		t.Fatal("旧 handler 的数据库直改 recovered 必须不再发生")
	}
}

func newRecoverTestEvaluator() *authorization.Evaluator {
	lookups := &fakeHTTPAuthLookups{
		endpoints: map[string]authorization.EndpointInfo{
			"ep-1": {OrgID: "org-1"},
		},
		actions: map[string]authorization.ActionInfo{
			"act-0": {OrgID: "org-1", TargetType: authorization.ResourceEndpoint, TargetID: "ep-1"},
		},
	}
	return authorization.NewEvaluator(lookups, lookups, lookups)
}

func TestGetActionIncludesEvents(t *testing.T) {
	s, store, _ := newActionHTTPServer(map[string]string{"agent:scan": "supported"})
	store.actions["act-1"] = runtime.Action{
		ID: "act-1", OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
		TargetID: "ep-1", Status: runtime.ActionApproved,
	}
	store.events["act-1"] = []runtime.ActionEvent{{
		ID: 1, ActionID: "act-1", Seq: 1, EventType: runtime.ActionEventStatusTransition,
		FromStatus: runtime.ActionRequested, ToStatus: runtime.ActionApproved,
		ActorType: "user", ActorID: "user-1",
	}}
	rec := httptest.NewRecorder()
	s.handleActionGet(rec, actionHTTPRequest(http.MethodGet, "/api/v1/actions/act-1", "", identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		ID     string `json:"id"`
		Events []struct {
			State string `json:"state"`
		} `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.ID != "act-1" || len(resp.Events) != 1 || resp.Events[0].State != "approved" {
		t.Fatalf("响应 = %+v", resp)
	}
}
