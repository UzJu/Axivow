package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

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

func (s *fakeActionRuntimeStore) ListActions(_ context.Context, orgID string, filter runtime.ActionListFilter) ([]runtime.Action, string, error) {
	statuses := make(map[runtime.ActionStatus]struct{}, len(filter.Statuses))
	for _, status := range filter.Statuses {
		statuses[runtime.CanonicalActionStatus(status)] = struct{}{}
	}
	out := make([]runtime.Action, 0, len(s.actions))
	for _, action := range s.actions {
		if action.OrganizationID != orgID {
			continue
		}
		if len(statuses) > 0 {
			if _, ok := statuses[runtime.CanonicalActionStatus(action.Status)]; !ok {
				continue
			}
		}
		if filter.Type != "" && action.Type != filter.Type {
			continue
		}
		if filter.TargetType != "" && action.TargetType != filter.TargetType {
			continue
		}
		if filter.TargetID != "" && action.TargetID != filter.TargetID {
			continue
		}
		if filter.CommandID != "" && action.ID != filter.CommandID {
			continue
		}
		if filter.Cursor != "" && action.ID <= filter.Cursor {
			continue
		}
		out = append(out, action)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	next := ""
	if len(out) > limit {
		next = out[limit-1].ID
		out = out[:limit]
	}
	return out, next, nil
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

func newActionHTTPServer(caps map[string]string) (*server, *fakeActionRuntimeStore) {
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
	service := runtime.NewActionService(store, evaluator)
	return &server{actions: service}, store
}

func actionHTTPRequest(method, target, body, role string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.SetPathValue("id", "act-1")
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1", Role: role}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

func TestCreateActionRequiresActionsIssuePermission(t *testing.T) {
	s, _ := newActionHTTPServer(map[string]string{"agent:scan": "supported"})
	handler := s.requirePermission(identity.PermActionsIssue, http.HandlerFunc(s.handleActionCreate))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, actionHTTPRequest(http.MethodPost, "/api/v1/actions", `{"action":"scan"}`, identity.RoleViewer))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d，期望 403", rec.Code)
	}
}

func TestCreateActionRejectsUnknownFields(t *testing.T) {
	s, store := newActionHTTPServer(map[string]string{"agent:scan": "supported"})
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

func TestCreateActionHighRiskReturnsAccepted(t *testing.T) {
	s, store := newActionHTTPServer(map[string]string{"os:process:enumerate": "supported"})
	body := `{"action":"kill_switch","target_type":"endpoint","target_id":"ep-1","reason":"隔离","idempotency_key":"k-kill"}`
	rec := httptest.NewRecorder()
	s.handleActionCreate(rec, actionHTTPRequest(http.MethodPost, "/api/v1/actions", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Action struct {
			State string `json:"state"`
		} `json:"action"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Action.State != "approved" {
		t.Fatalf("state = %q，期望 approved", resp.Action.State)
	}
	created, ok := store.actions["act-1"]
	if !ok || created.Status != runtime.ActionApproved {
		t.Fatalf("持久化动作 = %+v", created)
	}
}

func TestCreateActionDeniedReturns403(t *testing.T) {
	s, store := newActionHTTPServer(map[string]string{"agent:scan": "unsupported"})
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
	s, store := newActionHTTPServer(map[string]string{"agent:scan": "supported"})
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
	s, store := newActionHTTPServer(map[string]string{})
	store.actions["act-0"] = runtime.Action{
		ID: "act-0", OrganizationID: "org-1", Type: "kill_switch", TargetType: "endpoint",
		TargetID: "ep-1", Status: runtime.ActionSucceeded,
	}
	s.actions = runtime.NewActionService(store, newRecoverTestEvaluator())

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
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Action.Action != "recover" || resp.Action.TargetType != "endpoint" || resp.Action.TargetID != "ep-1" {
		t.Fatalf("response action = %+v，期望 recover/endpoint/ep-1", resp.Action)
	}
	if resp.Action.State != "approved" {
		t.Fatalf("state = %q，期望 approved", resp.Action.State)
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
	s, store := newActionHTTPServer(map[string]string{"agent:scan": "supported"})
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

// 列表筛选必须在分页前生效：带 status/type 条件时每页仍返回 limit 条，
// next_cursor 指向 keyset 边界。
func TestListActionsAppliesFiltersBeforePaging(t *testing.T) {
	s, store := newActionHTTPServer(map[string]string{})
	for _, id := range []string{"act-01", "act-02", "act-03"} {
		store.actions[id] = runtime.Action{
			ID: id, OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
			TargetID: "ep-1", Status: runtime.ActionFailed,
		}
	}
	// 不匹配筛选条件的行不能占用页内名额。
	store.actions["act-04"] = runtime.Action{
		ID: "act-04", OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
		TargetID: "ep-1", Status: runtime.ActionSucceeded,
	}
	store.actions["act-05"] = runtime.Action{
		ID: "act-05", OrganizationID: "org-1", Type: "kill_switch", TargetType: "endpoint",
		TargetID: "ep-1", Status: runtime.ActionFailed,
	}

	rec := httptest.NewRecorder()
	s.handleActionList(rec, actionHTTPRequest(http.MethodGet, "/api/v1/actions?status=failed&type=scan&limit=2", "", identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"items"`
		NextCursor *string `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("条目数 = %d，期望 2: %s", len(resp.Items), rec.Body.String())
	}
	if resp.Items[0].ID != "act-01" || resp.Items[1].ID != "act-02" {
		t.Fatalf("条目 = %+v，期望 act-01, act-02", resp.Items)
	}
	if resp.Items[0].State != "failed" {
		t.Fatalf("state = %q，期望 failed", resp.Items[0].State)
	}
	if resp.NextCursor == nil || *resp.NextCursor != "act-02" {
		t.Fatalf("next_cursor = %v，期望 act-02", resp.NextCursor)
	}
}

// The console resolves the operator report and credential revoke controls
// through action detail's dispatch snapshot; dropping it makes the whole
// uninstall evidence UI disappear.
type fakeUninstallTargetStore struct {
	*fakeActionRuntimeStore
	target runtime.UninstallReportTarget
}

func (f *fakeUninstallTargetStore) GetUninstallVerificationTarget(context.Context, string, string, string) (runtime.UninstallReportTarget, error) {
	return f.target, nil
}

func (f *fakeUninstallTargetStore) RecordUninstallOperatorReport(context.Context, string, string, string, string, runtime.UninstallVerification) error {
	return nil
}

func (f *fakeUninstallTargetStore) RevokeUninstallCredential(context.Context, string, string, string, string, string) (string, error) {
	return "", nil
}

func TestGetUninstallActionIncludesDispatchTarget(t *testing.T) {
	s, store := newActionHTTPServer(nil)
	store.actions["act-1"] = runtime.Action{
		ID: "act-1", OrganizationID: "org-1", Type: "uninstall", TargetType: "endpoint",
		TargetID: "ep-1", Status: runtime.ActionDispatched,
		ResultEvidence: map[string]any{"pending_reboot": true},
	}
	s.runtime = &fakeUninstallTargetStore{fakeActionRuntimeStore: store, target: runtime.UninstallReportTarget{
		UninstallVerificationTarget: runtime.UninstallVerificationTarget{
			ActionID: "act-1", EndpointID: "ep-1", InstallationID: "inst-1", OS: "linux",
			StateVersion: 2,
		},
		CredentialState: "active",
	}}
	rec := httptest.NewRecorder()
	s.handleActionGet(rec, actionHTTPRequest(http.MethodGet, "/api/v1/actions/act-1", "", identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		UninstallTarget *struct {
			InstallationID  string `json:"installation_id"`
			CredentialState string `json:"credential_state"`
		} `json:"uninstall_target"`
		UninstallPendingReboot bool `json:"uninstall_pending_reboot"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.UninstallTarget == nil || resp.UninstallTarget.InstallationID != "inst-1" || resp.UninstallTarget.CredentialState != "active" {
		t.Fatalf("uninstall_target = %+v，期望派发快照", resp.UninstallTarget)
	}
	if !resp.UninstallPendingReboot {
		t.Fatal("pending_reboot 证据没有透出")
	}
}
