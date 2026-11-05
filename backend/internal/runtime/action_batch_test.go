package runtime

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/authorization"
)

// batchActionStore adds target resolution, batch persistence and session
// lookups on top of fakeActionStore. It lets batch tests assert child rows and
// approval links without a database.
type batchActionStore struct {
	*fakeActionStore
	targets  map[string]ActionTarget
	groups   map[string][]ActionTarget
	sessions map[string]Session
	batches  []ActionBatch
	batchSeq int
	childSeq int
}

func newBatchActionStore() *batchActionStore {
	return &batchActionStore{
		fakeActionStore: newFakeActionStore(),
		targets:         map[string]ActionTarget{},
		groups:          map[string][]ActionTarget{},
		sessions:        map[string]Session{},
	}
}

func targetKey(targetType, targetID string) string {
	return targetType + "/" + targetID
}

func (s *batchActionStore) ResolveActionTarget(_ context.Context, orgID, targetType, targetID string) (ActionTarget, error) {
	target, ok := s.targets[targetKey(targetType, targetID)]
	if !ok {
		return ActionTarget{}, ErrNotFound
	}
	return target, nil
}

func (s *batchActionStore) ListActionTargets(_ context.Context, orgID, targetType, targetID string) ([]ActionTarget, error) {
	targets, ok := s.groups[targetKey(targetType, targetID)]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]ActionTarget(nil), targets...), nil
}

func (s *batchActionStore) GetAgentSession(_ context.Context, orgID, sessionID string) (Session, error) {
	session, ok := s.sessions[sessionID]
	if !ok || session.OrganizationID != orgID {
		return Session{}, ErrNotFound
	}
	return session, nil
}

func (s *batchActionStore) CreateActionBatch(_ context.Context, orgID string, batch ActionBatch, actions []Action) (ActionBatch, []Action, error) {
	for _, action := range actions {
		for _, existing := range s.actions {
			if existing.IdempotencyKey != "" && existing.IdempotencyKey == action.IdempotencyKey {
				return ActionBatch{}, nil, ErrDuplicateAction
			}
		}
	}
	s.batchSeq++
	batch.ID = fmt.Sprintf("batch-%d", s.batchSeq)
	batch.OrganizationID = orgID
	batch.CreatedAt = time.Now().UTC()
	s.batches = append(s.batches, batch)
	created := make([]Action, 0, len(actions))
	for _, action := range actions {
		s.childSeq++
		action.ID = fmt.Sprintf("child-%d", s.childSeq)
		action.OrganizationID = orgID
		action.ParentBatchID = batch.ID
		action.CreatedAt = time.Now().UTC()
		action.UpdatedAt = action.CreatedAt
		s.actions[action.ID] = action
		s.created = append(s.created, action)
		created = append(created, action)
	}
	return batch, created, nil
}

type batchTestEnv struct {
	store     *batchActionStore
	approvals *fakeApprovalService
	lookups   *fakeAuthLookups
	service   *ActionService
}

func newBatchTestEnv() *batchTestEnv {
	lookups := &fakeAuthLookups{
		endpoints:     map[string]authorization.EndpointInfo{},
		installations: map[string]authorization.InstallationInfo{},
		sessions:      map[string]authorization.SessionInfo{},
		actions:       map[string]authorization.ActionInfo{},
	}
	evaluator := authorization.NewEvaluator(lookups, lookups, lookups)
	store := newBatchActionStore()
	approvals := &fakeApprovalService{}
	service := NewActionService(store, evaluator, approvals)
	fixed := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return fixed }
	return &batchTestEnv{store: store, approvals: approvals, lookups: lookups, service: service}
}

func (e *batchTestEnv) addEndpoint(endpointID string, caps map[string]string) {
	e.lookups.endpoints[endpointID] = authorization.EndpointInfo{OrgID: "org-1", Capabilities: caps}
}

func TestCreateResolvesSessionTarget(t *testing.T) {
	env := newBatchTestEnv()
	env.addEndpoint("ep-1", map[string]string{"kill:session": "supported"})
	env.lookups.sessions["sess-uuid"] = authorization.SessionInfo{OrgID: "org-1", EndpointID: "ep-1"}
	env.store.sessions["sess-uuid"] = Session{
		ID: "sess-uuid", OrganizationID: "org-1", EndpointID: "ep-1",
		AgentProduct: "claude-code", NativeSessionID: "native-sess-1",
	}
	intent := ActionIntent{
		Type:           "kill_switch",
		TargetType:     "session",
		TargetID:       "sess-uuid",
		Reason:         "终止可疑会话",
		IdempotencyKey: "idem-session-1",
	}
	result, err := env.service.Create(context.Background(), userPrincipal("security_admin"), intent)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !result.PendingApproval || result.ApprovalRequest == nil {
		t.Fatal("session kill 需要审批")
	}
	action := result.Action
	if action.TargetType != "session" || action.TargetID != "sess-uuid" {
		t.Fatalf("target = %s/%s，期望 session/sess-uuid", action.TargetType, action.TargetID)
	}
	if action.Parameters["native_session_id"] != "native-sess-1" {
		t.Fatalf("native_session_id = %q", action.Parameters["native_session_id"])
	}
	if action.Parameters["product"] != "claude-code" {
		t.Fatalf("product = %q", action.Parameters["product"])
	}
	if result.ApprovalRequest.TargetType != "session" || result.ApprovalRequest.TargetID != "sess-uuid" {
		t.Fatalf("审批目标 = %s/%s", result.ApprovalRequest.TargetType, result.ApprovalRequest.TargetID)
	}
	wantHash, _ := ActionIntent{
		Type: "kill_switch", TargetType: "session", TargetID: "sess-uuid", Parameters: action.Parameters,
	}.ParamsHash()
	if result.ApprovalRequest.ParamsHash != wantHash {
		t.Fatalf("审批 params_hash 未绑定解析后的参数")
	}
}

func TestCreateResolvesNativeAgentInstanceToInstallation(t *testing.T) {
	env := newBatchTestEnv()
	env.addEndpoint("ep-1", map[string]string{"os:process:enumerate": "supported"})
	env.store.targets[targetKey("agent", "native-instance-1")] = ActionTarget{
		TargetType: "agent", TargetID: "native-instance-1", EndpointID: "ep-1",
		InstallationID: "inst-9", AgentProduct: "claude-code",
	}
	env.lookups.installations["inst-9"] = authorization.InstallationInfo{
		OrgID: "org-1", EndpointID: "ep-1",
		Capabilities: map[string]string{"os:process:enumerate": "supported"},
	}
	intent := ActionIntent{
		Type:           "kill_switch",
		TargetType:     "agent",
		TargetID:       "native-instance-1",
		Reason:         "终止实例",
		IdempotencyKey: "idem-agent-1",
	}
	result, err := env.service.Create(context.Background(), userPrincipal("security_admin"), intent)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if result.Action.TargetType != "agent" || result.Action.TargetID != "native-instance-1" {
		t.Fatalf("target = %s/%s，期望 agent/native-instance-1", result.Action.TargetType, result.Action.TargetID)
	}
	if result.Action.Parameters["product"] != "claude-code" {
		t.Fatalf("product = %q", result.Action.Parameters["product"])
	}
	if result.Action.Parameters["agent_installation_id"] != "inst-9" {
		t.Fatalf("agent_installation_id = %q，期望 inst-9", result.Action.Parameters["agent_installation_id"])
	}
	if result.ApprovalRequest == nil || result.ApprovalRequest.TargetType != "agent" {
		t.Fatalf("审批目标 = %+v", result.ApprovalRequest)
	}
}

func TestCreateRejectsUnknownSessionTarget(t *testing.T) {
	env := newBatchTestEnv()
	intent := ActionIntent{
		Type: "kill_switch", TargetType: "session", TargetID: "missing",
		Reason: "x", IdempotencyKey: "idem-missing",
	}
	_, err := env.service.Create(context.Background(), userPrincipal("security_admin"), intent)
	if !errors.Is(err, ErrInvalidActionTarget) || !errors.Is(err, ErrInvalidIntent) {
		t.Fatalf("err = %v，期望 invalid target", err)
	}
	if len(env.store.created) != 0 || len(env.approvals.created) != 0 {
		t.Fatal("无法解析的会话目标不得创建 action 或审批")
	}
}

func groupIntent(groupID, key string) ActionIntent {
	return ActionIntent{
		Type:           "kill_switch",
		TargetType:     "endpoint_group",
		TargetID:       groupID,
		Parameters:     map[string]string{"product": "claude-code"},
		Reason:         "组批量隔离",
		IdempotencyKey: key,
	}
}

func TestCreateBatchExpandsGroupWithSharedApproval(t *testing.T) {
	env := newBatchTestEnv()
	env.addEndpoint("ep-1", map[string]string{"os:process:enumerate": "supported"})
	env.addEndpoint("ep-2", map[string]string{"os:process:enumerate": "supported"})
	env.store.groups[targetKey("endpoint_group", "group-1")] = []ActionTarget{
		{TargetType: "endpoint", TargetID: "ep-1", EndpointID: "ep-1"},
		{TargetType: "endpoint", TargetID: "ep-2", EndpointID: "ep-2"},
	}
	result, err := env.service.CreateBatch(context.Background(), userPrincipal("security_admin"), groupIntent("group-1", "idem-group-1"))
	if err != nil {
		t.Fatalf("CreateBatch: %v", err)
	}
	if !result.PendingApproval || result.ApprovalRequest == nil {
		t.Fatal("批量 kill 需要审批")
	}
	if result.Batch.TargetType != "endpoint_group" || result.Batch.TargetCount != 2 {
		t.Fatalf("batch = %+v", result.Batch)
	}
	if len(result.Actions) != 2 {
		t.Fatalf("子 action 数 = %d，期望 2", len(result.Actions))
	}
	firstRequest := ""
	for i, action := range result.Actions {
		if action.ParentBatchID != result.Batch.ID {
			t.Fatalf("子 action %d parent_batch_id = %q，期望 %q", i, action.ParentBatchID, result.Batch.ID)
		}
		if action.Status != ActionPendingApproval {
			t.Fatalf("子 action %d status = %s，期望 pending_approval", i, action.Status)
		}
		if action.ApprovalRequestID != result.ApprovalRequest.ID {
			t.Fatalf("子 action %d approval_request_id = %q，期望 %q", i, action.ApprovalRequestID, result.ApprovalRequest.ID)
		}
		if firstRequest == "" {
			firstRequest = action.ApprovalRequestID
		} else if action.ApprovalRequestID != firstRequest {
			t.Fatal("批量子 action 必须共享同一个审批请求")
		}
		if action.Parameters["product"] != "claude-code" {
			t.Fatalf("子 action %d 参数未继承批次参数", i)
		}
	}
	if len(env.store.batches) != 1 {
		t.Fatalf("批次数 = %d，期望 1", len(env.store.batches))
	}
	if got := env.store.batches[0].Status; got != string(ActionPendingApproval) {
		t.Fatalf("batch status = %q", got)
	}
}

func TestCreateBatchRejectsEmptyGroup(t *testing.T) {
	env := newBatchTestEnv()
	env.store.groups[targetKey("endpoint_group", "empty")] = nil
	_, err := env.service.CreateBatch(context.Background(), userPrincipal("security_admin"), groupIntent("empty", "idem-empty"))
	if !errors.Is(err, ErrEmptyActionBatch) {
		t.Fatalf("err = %v，期望 ErrEmptyActionBatch", err)
	}
	if len(env.store.batches) != 0 || len(env.store.created) != 0 || len(env.approvals.created) != 0 {
		t.Fatal("空组不得创建批次、子动作或审批")
	}
}

func TestCreateBatchRejectsUnknownGroup(t *testing.T) {
	env := newBatchTestEnv()
	_, err := env.service.CreateBatch(context.Background(), userPrincipal("security_admin"), groupIntent("missing", "idem-missing-group"))
	if !errors.Is(err, ErrInvalidActionTarget) {
		t.Fatalf("err = %v，期望 ErrInvalidActionTarget", err)
	}
	if len(env.store.batches) != 0 || len(env.store.created) != 0 {
		t.Fatal("未知组不得创建批次")
	}
}

func TestCreateBatchRejectsTooManyTargets(t *testing.T) {
	env := newBatchTestEnv()
	targets := make([]ActionTarget, 0, MaxActionBatchTargets+1)
	for i := 0; i <= MaxActionBatchTargets; i++ {
		endpointID := fmt.Sprintf("ep-%d", i)
		targets = append(targets, ActionTarget{TargetType: "endpoint", TargetID: endpointID, EndpointID: endpointID})
		env.addEndpoint(endpointID, map[string]string{"os:process:enumerate": "supported"})
	}
	env.store.groups[targetKey("endpoint_group", "huge")] = targets
	_, err := env.service.CreateBatch(context.Background(), userPrincipal("security_admin"), groupIntent("huge", "idem-huge"))
	if !errors.Is(err, ErrActionBatchTooLarge) {
		t.Fatalf("err = %v，期望 ErrActionBatchTooLarge", err)
	}
	if len(env.store.batches) != 0 {
		t.Fatal("超限批次不得落库")
	}
}

func TestCreateBatchDeniedTargetCreatesNothing(t *testing.T) {
	env := newBatchTestEnv()
	env.addEndpoint("ep-1", map[string]string{"os:process:enumerate": "supported"})
	env.addEndpoint("ep-2", map[string]string{"os:process:enumerate": "unsupported"})
	env.store.groups[targetKey("endpoint_group", "group-1")] = []ActionTarget{
		{TargetType: "endpoint", TargetID: "ep-1", EndpointID: "ep-1"},
		{TargetType: "endpoint", TargetID: "ep-2", EndpointID: "ep-2"},
	}
	_, err := env.service.CreateBatch(context.Background(), userPrincipal("security_admin"), groupIntent("group-1", "idem-deny"))
	var denied *ActionDeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("err = %v，期望 ActionDeniedError", err)
	}
	if len(env.store.batches) != 0 || len(env.store.created) != 0 || len(env.approvals.created) != 0 {
		t.Fatal("任一目标被拒时整批不得落库")
	}
}

func TestCreateBatchDuplicateIdempotencyKeyCreatesSingleBatch(t *testing.T) {
	env := newBatchTestEnv()
	env.addEndpoint("ep-1", map[string]string{"os:process:enumerate": "supported"})
	env.store.groups[targetKey("endpoint_group", "group-1")] = []ActionTarget{
		{TargetType: "endpoint", TargetID: "ep-1", EndpointID: "ep-1"},
	}
	if _, err := env.service.CreateBatch(context.Background(), userPrincipal("security_admin"), groupIntent("group-1", "idem-once")); err != nil {
		t.Fatalf("首次 CreateBatch: %v", err)
	}
	_, err := env.service.CreateBatch(context.Background(), userPrincipal("security_admin"), groupIntent("group-1", "idem-once"))
	if !errors.Is(err, ErrDuplicateAction) {
		t.Fatalf("err = %v，期望 ErrDuplicateAction", err)
	}
	if len(env.store.batches) != 1 {
		t.Fatalf("批次数 = %d，期望 1", len(env.store.batches))
	}
	if len(env.store.created) != 1 {
		t.Fatalf("子 action 数 = %d，期望 1", len(env.store.created))
	}
}

func TestValidateBatchIntentRejectsSingleTarget(t *testing.T) {
	intent := ActionIntent{
		Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1",
		Reason: "x", IdempotencyKey: "k",
	}
	if err := validateBatchIntent(intent); !errors.Is(err, ErrInvalidIntent) {
		t.Fatalf("err = %v，期望 ErrInvalidIntent", err)
	}
}

var _ approval.Service = (*fakeApprovalService)(nil)
