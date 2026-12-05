package runtime

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/authorization"
)

type fakeActionStore struct {
	Store

	actions      map[string]Action
	events       map[string][]ActionEvent
	created      []Action
	createErr    error
	seq          int
	nextEvent    int64
	sessions     map[string]Session
	agentTargets map[string]ActionTarget
}

func newFakeActionStore() *fakeActionStore {
	return &fakeActionStore{
		actions:      map[string]Action{},
		events:       map[string][]ActionEvent{},
		sessions:     map[string]Session{},
		agentTargets: map[string]ActionTarget{},
	}
}

func (s *fakeActionStore) GetAgentSession(_ context.Context, orgID, sessionID string) (Session, error) {
	session, ok := s.sessions[sessionID]
	if !ok || session.OrganizationID != orgID {
		return Session{}, ErrNotFound
	}
	return session, nil
}

func (s *fakeActionStore) ResolveActionTarget(_ context.Context, orgID, targetType, targetID string) (ActionTarget, error) {
	target, ok := s.agentTargets[targetID]
	if !ok || targetType != TargetTypeAgent {
		return ActionTarget{}, ErrNotFound
	}
	return target, nil
}

func (s *fakeActionStore) ListActionTargets(context.Context, string, string, string) ([]ActionTarget, error) {
	return nil, nil
}

func (s *fakeActionStore) CreateAction(_ context.Context, orgID string, action Action) (Action, error) {
	if s.createErr != nil {
		return Action{}, s.createErr
	}
	for _, existing := range s.actions {
		if existing.IdempotencyKey != "" && existing.IdempotencyKey == action.IdempotencyKey {
			return Action{}, ErrDuplicateAction
		}
	}
	s.seq++
	action.ID = fmt.Sprintf("act-%d", s.seq)
	action.OrganizationID = orgID
	action.CreatedAt = time.Now().UTC()
	action.UpdatedAt = action.CreatedAt
	s.actions[action.ID] = action
	s.created = append(s.created, action)
	return action, nil
}

func (s *fakeActionStore) GetAction(_ context.Context, orgID, actionID string) (Action, error) {
	action, ok := s.actions[actionID]
	if !ok || action.OrganizationID != orgID {
		return Action{}, ErrNotFound
	}
	return action, nil
}

func (s *fakeActionStore) ListActions(_ context.Context, orgID, _ string, _ int) ([]Action, string, error) {
	out := make([]Action, 0, len(s.actions))
	for _, action := range s.actions {
		if action.OrganizationID == orgID {
			out = append(out, action)
		}
	}
	return out, "", nil
}

func (s *fakeActionStore) ListActionEvents(_ context.Context, orgID, actionID string) ([]ActionEvent, error) {
	action, ok := s.actions[actionID]
	if !ok || action.OrganizationID != orgID {
		return nil, ErrNotFound
	}
	return s.events[actionID], nil
}

func (s *fakeActionStore) TransitionAction(_ context.Context, orgID, actionID string, from, to ActionStatus, actorType, actorID, reason string, _ map[string]any) (Action, error) {
	action, err := s.GetAction(context.Background(), orgID, actionID)
	if err != nil {
		return Action{}, err
	}
	if !ActionStatusEquivalent(action.Status, from) {
		return Action{}, ErrActionStateConflict
	}
	if !CanTransitionAction(action.Type, action.Status, to) {
		return Action{}, ErrInvalidActionTransition
	}
	action.Status = CanonicalActionStatus(to)
	action.Reason = reason
	action.StateVersion++
	s.actions[actionID] = action
	s.nextEvent++
	s.events[actionID] = append(s.events[actionID], ActionEvent{
		ID: s.nextEvent, OrganizationID: orgID, ActionID: actionID, Seq: s.nextEvent,
		EventType: ActionEventStatusTransition, FromStatus: from, ToStatus: action.Status,
		ActorType: actorType, ActorID: actorID, Reason: reason, CreatedAt: time.Now().UTC(),
	})
	return action, nil
}

type fakeAuthLookups struct {
	endpoints     map[string]authorization.EndpointInfo
	installations map[string]authorization.InstallationInfo
	sessions      map[string]authorization.SessionInfo
	actions       map[string]authorization.ActionInfo
}

func (l *fakeAuthLookups) LookupEndpoint(_ context.Context, endpointID string) (authorization.EndpointInfo, error) {
	info, ok := l.endpoints[endpointID]
	if !ok {
		return authorization.EndpointInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func (l *fakeAuthLookups) LookupInstallation(_ context.Context, installationID string) (authorization.InstallationInfo, error) {
	info, ok := l.installations[installationID]
	if !ok {
		return authorization.InstallationInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func (l *fakeAuthLookups) LookupSession(_ context.Context, sessionID string) (authorization.SessionInfo, error) {
	info, ok := l.sessions[sessionID]
	if !ok {
		return authorization.SessionInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func (l *fakeAuthLookups) LookupAction(_ context.Context, actionID string) (authorization.ActionInfo, error) {
	info, ok := l.actions[actionID]
	if !ok {
		return authorization.ActionInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

type actionTestEnv struct {
	store   *fakeActionStore
	lookups *fakeAuthLookups
	service *ActionService
}

func newActionTestEnv(endpointCaps map[string]string) *actionTestEnv {
	lookups := &fakeAuthLookups{
		endpoints: map[string]authorization.EndpointInfo{
			"ep-1": {OrgID: "org-1", Capabilities: endpointCaps},
		},
		installations: map[string]authorization.InstallationInfo{},
		sessions:      map[string]authorization.SessionInfo{},
		actions:       map[string]authorization.ActionInfo{},
	}
	evaluator := authorization.NewEvaluator(lookups, lookups, lookups)
	store := newFakeActionStore()
	service := NewActionService(store, evaluator)
	fixed := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return fixed }
	return &actionTestEnv{store: store, lookups: lookups, service: service}
}

func userPrincipal(role string) authorization.Principal {
	return authorization.Principal{Kind: authorization.PrincipalUser, OrgID: "org-1", UserID: "user-1", Role: role}
}

func scanIntent() ActionIntent {
	return ActionIntent{
		Type:           "scan",
		TargetType:     "endpoint",
		TargetID:       "ep-1",
		Parameters:     map[string]string{"depth": "quick", "paths": "/tmp"},
		Reason:         "例行扫描",
		IdempotencyKey: "idem-scan-1",
	}
}

func TestActionServiceAllowCreatesApprovedAction(t *testing.T) {
	env := newActionTestEnv(map[string]string{"agent:scan": "supported"})
	result, err := env.service.Create(context.Background(), userPrincipal("security_admin"), scanIntent())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if result.Action.Status != ActionApproved {
		t.Fatalf("status = %s，期望 approved", result.Action.Status)
	}
	if result.Action.RequiredCapability != "agent:scan" {
		t.Fatalf("required_capability = %q，期望 agent:scan", result.Action.RequiredCapability)
	}
	if result.Action.IntentHash == "" {
		t.Fatal("approved action 必须写入 intent_hash")
	}
	if result.Action.ExpiresAt == nil {
		t.Fatal("approved action 必须写入 expires_at")
	}
	if result.Action.CreatedByActorType != "user" || result.Action.CreatedByActorID != "user-1" {
		t.Fatalf("created_by = %s/%s", result.Action.CreatedByActorType, result.Action.CreatedByActorID)
	}
}

func TestActionServiceHighRiskKillCreatesApprovedAction(t *testing.T) {
	env := newActionTestEnv(map[string]string{"os:process:enumerate": "supported"})
	intent := ActionIntent{
		Type:           "kill_switch",
		TargetType:     "endpoint",
		TargetID:       "ep-1",
		Parameters:     map[string]string{"scope": "all-agents"},
		Reason:         "疑似横向移动",
		IdempotencyKey: "idem-kill-1",
	}
	result, err := env.service.Create(context.Background(), userPrincipal("security_admin"), intent)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if result.Action.Status != ActionApproved {
		t.Fatalf("status = %s，期望 approved", result.Action.Status)
	}
	if result.Action.RequiredCapability != "os:process:enumerate" {
		t.Fatalf("required_capability = %q", result.Action.RequiredCapability)
	}
}

func TestActionServiceDenyCreatesNothing(t *testing.T) {
	env := newActionTestEnv(map[string]string{"agent:scan": "unsupported"})
	_, err := env.service.Create(context.Background(), userPrincipal("security_admin"), scanIntent())
	var denied *ActionDeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("err = %v，期望 ActionDeniedError", err)
	}
	if denied.ReasonCode != authorization.ReasonCapabilityUnsupported {
		t.Fatalf("reason = %q", denied.ReasonCode)
	}
	if len(env.store.created) != 0 {
		t.Fatal("deny 不应创建 action")
	}
}

func TestActionServiceDuplicateIdempotencyKeyIsExplicit(t *testing.T) {
	env := newActionTestEnv(map[string]string{"agent:scan": "supported"})
	env.store.createErr = ErrDuplicateAction
	_, err := env.service.Create(context.Background(), userPrincipal("security_admin"), scanIntent())
	if !errors.Is(err, ErrDuplicateAction) {
		t.Fatalf("err = %v，期望 ErrDuplicateAction", err)
	}
}

func TestActionServiceCancelRejectsTerminalAction(t *testing.T) {
	env := newActionTestEnv(map[string]string{"agent:scan": "supported"})
	env.store.actions["act-1"] = Action{
		ID: "act-1", OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
		TargetID: "ep-1", Status: ActionSucceeded,
	}
	env.lookups.actions["act-1"] = authorization.ActionInfo{OrgID: "org-1", TargetType: authorization.ResourceEndpoint, TargetID: "ep-1"}
	_, err := env.service.Cancel(context.Background(), userPrincipal("security_admin"), "act-1", "误报")
	if !errors.Is(err, ErrActionTerminal) {
		t.Fatalf("err = %v，期望 ErrActionTerminal", err)
	}
}

func TestActionServiceCancelTransitionsNonTerminalAction(t *testing.T) {
	env := newActionTestEnv(map[string]string{"agent:scan": "supported"})
	env.store.actions["act-1"] = Action{
		ID: "act-1", OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
		TargetID: "ep-1", Status: ActionApproved,
	}
	env.lookups.actions["act-1"] = authorization.ActionInfo{OrgID: "org-1", TargetType: authorization.ResourceEndpoint, TargetID: "ep-1"}
	updated, err := env.service.Cancel(context.Background(), userPrincipal("security_admin"), "act-1", "误报")
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if updated.Status != ActionCancelled {
		t.Fatalf("status = %s，期望 cancelled", updated.Status)
	}
	if len(env.store.events["act-1"]) != 1 {
		t.Fatalf("事件数 = %d，期望 1", len(env.store.events["act-1"]))
	}
}

func TestIntentHashBindsParameters(t *testing.T) {
	base := scanIntent()
	h1, err := base.IntentHash()
	if err != nil {
		t.Fatalf("IntentHash: %v", err)
	}
	base.Parameters["depth"] = "full"
	h2, err := base.IntentHash()
	if err != nil {
		t.Fatalf("IntentHash: %v", err)
	}
	if h1 == h2 {
		t.Fatal("参数变化后 intent_hash 必须变化")
	}
	reordered := scanIntent()
	reordered.Parameters = map[string]string{"paths": "/tmp", "depth": "quick"}
	h3, err := reordered.IntentHash()
	if err != nil {
		t.Fatalf("IntentHash: %v", err)
	}
	hBase, _ := scanIntent().IntentHash()
	if h3 != hBase {
		t.Fatal("参数插入顺序不应影响 intent_hash")
	}
	paramsA, _ := scanIntent().ParamsHash()
	changed := scanIntent()
	changed.Parameters["depth"] = "full"
	paramsB, _ := changed.ParamsHash()
	if paramsA == paramsB {
		t.Fatal("参数变化后 params_hash 必须变化")
	}
}

func TestActionServiceRecoverCreatesEndpointCommandAndRequestsRecovery(t *testing.T) {
	env := newActionTestEnv(map[string]string{})
	env.lookups.actions["act-9"] = authorization.ActionInfo{OrgID: "org-1", TargetType: authorization.ResourceEndpoint, TargetID: "ep-1"}
	env.store.actions["act-9"] = Action{
		ID: "act-9", OrganizationID: "org-1", Type: "kill_switch", TargetType: "endpoint",
		TargetID: "ep-1", Status: ActionSucceeded, Reason: "已隔离",
	}

	result, err := env.service.Recover(context.Background(), userPrincipal("security_admin"), "act-9", "恢复端点", "idem-recover-1")
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if result.Action.Type != "recover" || result.Action.TargetType != "endpoint" || result.Action.TargetID != "ep-1" {
		t.Fatalf("recover action = %s/%s/%s，期望 recover/endpoint/ep-1",
			result.Action.Type, result.Action.TargetType, result.Action.TargetID)
	}
	if result.Action.Parameters["original_action_id"] != "act-9" ||
		result.Action.Parameters["original_target_type"] != "endpoint" ||
		result.Action.Parameters["original_target_id"] != "ep-1" {
		t.Fatalf("parameters = %+v", result.Action.Parameters)
	}
	original := env.store.actions["act-9"]
	if original.Status != ActionRecoveryRequested {
		t.Fatalf("原动作状态 = %s，期望 recovery_requested（不得直接 recovered）", original.Status)
	}
}

func TestActionServiceRecoverRejectsNonTerminalOriginal(t *testing.T) {
	for _, status := range []ActionStatus{
		ActionRequested, ActionApproved, ActionDispatched,
		ActionExecuting, ActionRecoveryRequested, ActionRecovering, ActionRecovered,
		ActionVerified, ActionCancelled,
	} {
		env := newActionTestEnv(map[string]string{})
		env.lookups.actions["act-9"] = authorization.ActionInfo{OrgID: "org-1", TargetType: authorization.ResourceEndpoint, TargetID: "ep-1"}
		env.store.actions["act-9"] = Action{
			ID: "act-9", OrganizationID: "org-1", Type: "kill_switch", TargetType: "endpoint",
			TargetID: "ep-1", Status: status,
		}
		_, err := env.service.Recover(context.Background(), userPrincipal("security_admin"), "act-9", "恢复", "idem-"+string(status))
		if !errors.Is(err, ErrActionTerminal) {
			t.Fatalf("status %s: err = %v，期望 ErrActionTerminal", status, err)
		}
		if len(env.store.created) != 0 {
			t.Fatalf("status %s: 非法原状态不得创建 action", status)
		}
	}
}

func TestActionServiceRecoverResolvesSessionEndpoint(t *testing.T) {
	env := newActionTestEnv(map[string]string{})
	env.store.sessions["sess-1"] = Session{
		ID: "sess-1", OrganizationID: "org-1", EndpointID: "ep-1",
		AgentProduct: "claude-code", NativeSessionID: "native-1",
	}
	env.store.actions["act-s"] = Action{
		ID: "act-s", OrganizationID: "org-1", Type: "kill_switch", TargetType: "session",
		TargetID: "sess-1", Status: ActionSucceeded,
	}
	env.lookups.actions["act-s"] = authorization.ActionInfo{OrgID: "org-1", TargetType: authorization.ResourceSession, TargetID: "sess-1"}

	result, err := env.service.Recover(context.Background(), userPrincipal("security_admin"), "act-s", "恢复会话", "idem-recover-session")
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if result.Action.TargetType != "endpoint" || result.Action.TargetID != "ep-1" {
		t.Fatalf("recover target = %s/%s，期望 endpoint/ep-1", result.Action.TargetType, result.Action.TargetID)
	}
	if result.Action.Parameters["original_target_type"] != "session" ||
		result.Action.Parameters["original_target_id"] != "sess-1" {
		t.Fatalf("parameters = %+v", result.Action.Parameters)
	}
	if got := env.store.actions["act-s"].Status; got != ActionRecoveryRequested {
		t.Fatalf("原会话动作状态 = %s，期望 recovery_requested", got)
	}
}

func TestActionServiceRecoverResolvesAgentEndpoint(t *testing.T) {
	env := newActionTestEnv(map[string]string{})
	env.store.agentTargets["inst-1"] = ActionTarget{
		TargetType: "agent", TargetID: "inst-1", EndpointID: "ep-1",
		InstallationID: "inst-1", AgentProduct: "claude-code",
	}
	env.store.actions["act-a"] = Action{
		ID: "act-a", OrganizationID: "org-1", Type: "kill_switch", TargetType: "agent",
		TargetID: "inst-1", Status: ActionPartial,
	}
	env.lookups.actions["act-a"] = authorization.ActionInfo{OrgID: "org-1", TargetType: authorization.ResourceAgentInstallation, TargetID: "inst-1"}

	result, err := env.service.Recover(context.Background(), userPrincipal("security_admin"), "act-a", "恢复 Agent", "idem-recover-agent")
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if result.Action.TargetType != "endpoint" || result.Action.TargetID != "ep-1" {
		t.Fatalf("recover target = %s/%s，期望 endpoint/ep-1", result.Action.TargetType, result.Action.TargetID)
	}
	if got := env.store.actions["act-a"].Status; got != ActionRecoveryRequested {
		t.Fatalf("原 Agent 动作状态 = %s，期望 recovery_requested", got)
	}
}

func TestActionServiceRecoverDuplicateIdempotencyKeyIsExplicit(t *testing.T) {
	env := newActionTestEnv(map[string]string{})
	env.store.actions["act-existing"] = Action{
		ID: "act-existing", OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
		TargetID: "ep-1", Status: ActionSucceeded, IdempotencyKey: "idem-recover-1",
	}
	env.store.actions["act-9"] = Action{
		ID: "act-9", OrganizationID: "org-1", Type: "kill_switch", TargetType: "endpoint",
		TargetID: "ep-1", Status: ActionSucceeded,
	}
	env.lookups.actions["act-9"] = authorization.ActionInfo{OrgID: "org-1", TargetType: authorization.ResourceEndpoint, TargetID: "ep-1"}

	_, err := env.service.Recover(context.Background(), userPrincipal("security_admin"), "act-9", "恢复", "idem-recover-1")
	if !errors.Is(err, ErrDuplicateAction) {
		t.Fatalf("err = %v，期望 ErrDuplicateAction", err)
	}
	if got := env.store.actions["act-9"].Status; got != ActionSucceeded {
		t.Fatalf("幂等冲突时原动作不应改变，当前 %s", got)
	}
}

func TestActionServiceCreateRejectsRecoverIntent(t *testing.T) {
	env := newActionTestEnv(map[string]string{})
	intent := ActionIntent{
		Type:           "recover",
		TargetType:     "action",
		TargetID:       "act-9",
		Reason:         "恢复端点",
		IdempotencyKey: "idem-recover-create",
	}
	_, err := env.service.Create(context.Background(), userPrincipal("security_admin"), intent)
	if !errors.Is(err, ErrInvalidIntent) {
		t.Fatalf("err = %v，期望 ErrInvalidIntent", err)
	}
	if len(env.store.created) != 0 {
		t.Fatal("recover 不得经通用 Create 创建")
	}
}

func TestActionIntentValidationRejectsUnregisteredCombination(t *testing.T) {
	intent := ActionIntent{
		Type: "kill_switch", TargetType: "action", TargetID: "act-1",
		Reason: "x", IdempotencyKey: "k",
	}
	if err := intent.Validate(); !errors.Is(err, ErrInvalidIntent) {
		t.Fatalf("err = %v，期望 ErrInvalidIntent", err)
	}
}
