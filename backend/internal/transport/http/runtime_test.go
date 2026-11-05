package httptransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// fakeKillSwitchStore adds session lookups, target resolution and batch
// persistence to the existing P2.3 HTTP fake.
type fakeKillSwitchStore struct {
	*fakeActionRuntimeStore
	sessions map[string]runtime.Session
	targets  map[string]runtime.ActionTarget
	groups   map[string][]runtime.ActionTarget
	batches  []runtime.ActionBatch
	batchSeq int
	childSeq int
}

func newFakeKillSwitchStore() *fakeKillSwitchStore {
	return &fakeKillSwitchStore{
		fakeActionRuntimeStore: newFakeActionRuntimeStore(),
		sessions:               map[string]runtime.Session{},
		targets:                map[string]runtime.ActionTarget{},
		groups:                 map[string][]runtime.ActionTarget{},
	}
}

func (s *fakeKillSwitchStore) GetAgentSession(_ context.Context, orgID, sessionID string) (runtime.Session, error) {
	session, ok := s.sessions[sessionID]
	if !ok || session.OrganizationID != orgID {
		return runtime.Session{}, runtime.ErrNotFound
	}
	return session, nil
}

func (s *fakeKillSwitchStore) ResolveActionTarget(_ context.Context, orgID, targetType, targetID string) (runtime.ActionTarget, error) {
	target, ok := s.targets[targetType+"/"+targetID]
	if !ok {
		return runtime.ActionTarget{}, runtime.ErrNotFound
	}
	return target, nil
}

func (s *fakeKillSwitchStore) ListActionTargets(_ context.Context, orgID, targetType, targetID string) ([]runtime.ActionTarget, error) {
	targets, ok := s.groups[targetType+"/"+targetID]
	if !ok {
		return nil, runtime.ErrNotFound
	}
	return append([]runtime.ActionTarget(nil), targets...), nil
}

func (s *fakeKillSwitchStore) CreateActionBatch(_ context.Context, orgID string, batch runtime.ActionBatch, actions []runtime.Action) (runtime.ActionBatch, []runtime.Action, error) {
	for _, action := range actions {
		for _, existing := range s.actions {
			if existing.IdempotencyKey == action.IdempotencyKey {
				return runtime.ActionBatch{}, nil, runtime.ErrDuplicateAction
			}
		}
	}
	s.batchSeq++
	batch.ID = fmt.Sprintf("batch-%d", s.batchSeq)
	batch.CreatedAt = time.Now().UTC()
	s.batches = append(s.batches, batch)
	created := make([]runtime.Action, 0, len(actions))
	for _, action := range actions {
		s.childSeq++
		action.ID = fmt.Sprintf("child-%d", s.childSeq)
		action.OrganizationID = orgID
		action.ParentBatchID = batch.ID
		action.CreatedAt = time.Now().UTC()
		s.actions[action.ID] = action
		created = append(created, action)
	}
	return batch, created, nil
}

// killAuthLookups implements EndpointLookup/SessionLookup/ActionLookup for the
// kill-switch handler tests.
type killAuthLookups struct {
	endpoints     map[string]authorization.EndpointInfo
	installations map[string]authorization.InstallationInfo
	sessions      map[string]authorization.SessionInfo
	actions       map[string]authorization.ActionInfo
}

func (l *killAuthLookups) LookupEndpoint(_ context.Context, endpointID string) (authorization.EndpointInfo, error) {
	info, ok := l.endpoints[endpointID]
	if !ok {
		return authorization.EndpointInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func (l *killAuthLookups) LookupInstallation(_ context.Context, installationID string) (authorization.InstallationInfo, error) {
	info, ok := l.installations[installationID]
	if !ok {
		return authorization.InstallationInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func (l *killAuthLookups) LookupSession(_ context.Context, sessionID string) (authorization.SessionInfo, error) {
	info, ok := l.sessions[sessionID]
	if !ok {
		return authorization.SessionInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func (l *killAuthLookups) LookupAction(_ context.Context, actionID string) (authorization.ActionInfo, error) {
	info, ok := l.actions[actionID]
	if !ok {
		return authorization.ActionInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func newKillSwitchHTTPServer() (*server, *fakeKillSwitchStore, *fakeApprovalService, *killAuthLookups) {
	store := newFakeKillSwitchStore()
	lookups := &killAuthLookups{
		endpoints:     map[string]authorization.EndpointInfo{},
		installations: map[string]authorization.InstallationInfo{},
		sessions:      map[string]authorization.SessionInfo{},
		actions:       map[string]authorization.ActionInfo{},
	}
	evaluator := authorization.NewEvaluator(lookups, lookups, lookups)
	approvals := &fakeApprovalService{createFn: func(_ context.Context, orgID, requestedBy string, in approval.CreateInput) (approval.Request, error) {
		return approval.Request{
			ID: "req-kill", OrganizationID: orgID, Action: in.Action,
			TargetType: in.TargetType, TargetID: in.TargetID,
			ParamsHash: in.ParamsHash, IntentHash: in.IntentHash,
			RequestedBy: requestedBy, RequiredApprovals: in.RequiredApprovals,
			ApproverRole: in.ApproverRole, Status: approval.StatusPending,
		}, nil
	}}
	service := runtime.NewActionService(store, evaluator, approvals)
	return &server{actions: service}, store, approvals, lookups
}

func killSwitchRequestFor(body string, role string) *http.Request {
	return actionHTTPRequest(http.MethodPost, "/api/v1/actions/kill-switch", body, role)
}

func TestIssueKillSwitchEndpointThroughActionService(t *testing.T) {
	s, store, _, lookups := newKillSwitchHTTPServer()
	lookups.endpoints["ep-1"] = authorization.EndpointInfo{
		OrgID: "org-1", Capabilities: map[string]string{"os:process:enumerate": "supported"},
	}
	body := `{"target_type":"endpoint","target_id":"ep-1","product":"claude-code","reason":"隔离","idempotency_key":"k-ep"}`
	rec := httptest.NewRecorder()
	s.handleIssueKillSwitch(rec, killSwitchRequestFor(body, "security_admin"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		ID                string `json:"id"`
		Status            string `json:"status"`
		TargetType        string `json:"target_type"`
		ApprovalRequestID string `json:"approval_request_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Status != "pending_approval" || resp.TargetType != "endpoint" {
		t.Fatalf("action = %+v", resp)
	}
	if resp.ApprovalRequestID != "req-kill" {
		t.Fatalf("approval_request_id = %q，期望 req-kill", resp.ApprovalRequestID)
	}
	if len(store.actions) != 1 {
		t.Fatalf("持久化动作数 = %d，期望 1", len(store.actions))
	}
}

func TestIssueKillSwitchSessionTargetResolvesNativeSession(t *testing.T) {
	s, store, _, lookups := newKillSwitchHTTPServer()
	lookups.endpoints["ep-1"] = authorization.EndpointInfo{
		OrgID: "org-1", Capabilities: map[string]string{"kill:session": "supported"},
	}
	lookups.sessions["sess-uuid"] = authorization.SessionInfo{OrgID: "org-1", EndpointID: "ep-1"}
	store.sessions["sess-uuid"] = runtime.Session{
		ID: "sess-uuid", OrganizationID: "org-1", EndpointID: "ep-1",
		AgentProduct: "claude-code", NativeSessionID: "native-1",
	}
	body := `{"target_type":"session","target_id":"sess-uuid","reason":"终止会话","idempotency_key":"k-sess"}`
	rec := httptest.NewRecorder()
	s.handleIssueKillSwitch(rec, killSwitchRequestFor(body, "security_admin"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		TargetType string            `json:"target_type"`
		TargetID   string            `json:"target_id"`
		Parameters map[string]string `json:"parameters"`
		Status     string            `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.TargetType != "session" || resp.TargetID != "sess-uuid" {
		t.Fatalf("target = %s/%s", resp.TargetType, resp.TargetID)
	}
	if resp.Parameters["native_session_id"] != "native-1" || resp.Parameters["product"] != "claude-code" {
		t.Fatalf("parameters = %+v", resp.Parameters)
	}
}

func TestIssueKillSwitchGroupCreatesBatchWithSharedApproval(t *testing.T) {
	s, store, _, lookups := newKillSwitchHTTPServer()
	lookups.endpoints["ep-1"] = authorization.EndpointInfo{OrgID: "org-1", Capabilities: map[string]string{"os:process:enumerate": "supported"}}
	lookups.endpoints["ep-2"] = authorization.EndpointInfo{OrgID: "org-1", Capabilities: map[string]string{"os:process:enumerate": "supported"}}
	store.groups["endpoint_group/group-1"] = []runtime.ActionTarget{
		{TargetType: "endpoint", TargetID: "ep-1", EndpointID: "ep-1"},
		{TargetType: "endpoint", TargetID: "ep-2", EndpointID: "ep-2"},
	}
	body := `{"target_type":"endpoint_group","target_id":"group-1","product":"claude-code","reason":"批量隔离","idempotency_key":"k-group"}`
	rec := httptest.NewRecorder()
	s.handleIssueKillSwitch(rec, killSwitchRequestFor(body, "security_admin"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Batch struct {
			ID          string `json:"id"`
			TargetType  string `json:"target_type"`
			TargetCount int    `json:"target_count"`
		} `json:"batch"`
		Actions []struct {
			TargetType        string `json:"target_type"`
			ParentBatchID     string `json:"parent_batch_id"`
			ApprovalRequestID string `json:"approval_request_id"`
		} `json:"actions"`
		ApprovalRequest *struct {
			ID string `json:"id"`
		} `json:"approval_request"`
		PendingApproval bool `json:"pending_approval"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Batch.TargetType != "endpoint_group" || resp.Batch.TargetCount != 2 {
		t.Fatalf("batch = %+v", resp.Batch)
	}
	if len(resp.Actions) != 2 {
		t.Fatalf("子 action 数 = %d，期望 2", len(resp.Actions))
	}
	for _, action := range resp.Actions {
		if action.ParentBatchID != resp.Batch.ID {
			t.Fatalf("parent_batch_id = %q，期望 %q", action.ParentBatchID, resp.Batch.ID)
		}
		if resp.ApprovalRequest == nil || action.ApprovalRequestID != resp.ApprovalRequest.ID {
			t.Fatal("批量子 action 必须共享同一个审批请求")
		}
	}
	if !resp.PendingApproval {
		t.Fatal("批量 kill 应要求审批")
	}
}

func TestIssueKillSwitchRejectsInvalidTargetType(t *testing.T) {
	s, store, _, _ := newKillSwitchHTTPServer()
	body := `{"target_type":"organization","target_id":"org-1","reason":"x","idempotency_key":"k1"}`
	rec := httptest.NewRecorder()
	s.handleIssueKillSwitch(rec, killSwitchRequestFor(body, "security_admin"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
	if len(store.actions) != 0 {
		t.Fatal("非法目标类型不得创建 action")
	}
}

func TestIssueKillSwitchEmptyGroupReturns4xx(t *testing.T) {
	s, store, _, _ := newKillSwitchHTTPServer()
	store.groups["endpoint_group/empty"] = nil
	body := `{"target_type":"endpoint_group","target_id":"empty","reason":"x","idempotency_key":"k-empty"}`
	rec := httptest.NewRecorder()
	s.handleIssueKillSwitch(rec, killSwitchRequestFor(body, "security_admin"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
	if len(store.batches) != 0 {
		t.Fatal("空组不得创建批次")
	}
}

func TestIssueKillSwitchDuplicateKeyReturns409(t *testing.T) {
	s, store, _, lookups := newKillSwitchHTTPServer()
	lookups.endpoints["ep-1"] = authorization.EndpointInfo{OrgID: "org-1", Capabilities: map[string]string{"os:process:enumerate": "supported"}}
	store.groups["endpoint_group/group-1"] = []runtime.ActionTarget{
		{TargetType: "endpoint", TargetID: "ep-1", EndpointID: "ep-1"},
	}
	body := `{"target_type":"endpoint_group","target_id":"group-1","reason":"x","idempotency_key":"k-dup"}`
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		s.handleIssueKillSwitch(rec, killSwitchRequestFor(body, "security_admin"))
		if i == 0 && rec.Code != http.StatusAccepted {
			t.Fatalf("首次 status = %d: %s", rec.Code, rec.Body.String())
		}
		if i == 1 && rec.Code != http.StatusConflict {
			t.Fatalf("重试 status = %d，期望 409: %s", rec.Code, rec.Body.String())
		}
	}
	if len(store.batches) != 1 {
		t.Fatalf("批次数 = %d，期望 1", len(store.batches))
	}
}

func TestIssueKillSwitchDeniedReturns403(t *testing.T) {
	s, store, _, lookups := newKillSwitchHTTPServer()
	lookups.endpoints["ep-1"] = authorization.EndpointInfo{OrgID: "org-1", Capabilities: map[string]string{"os:process:enumerate": "unsupported"}}
	body := `{"target_type":"endpoint","target_id":"ep-1","reason":"x","idempotency_key":"k-denied"}`
	rec := httptest.NewRecorder()
	s.handleIssueKillSwitch(rec, killSwitchRequestFor(body, "security_admin"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d，期望 403: %s", rec.Code, rec.Body.String())
	}
	if len(store.actions) != 0 {
		t.Fatal("deny 不得创建 action")
	}
}
