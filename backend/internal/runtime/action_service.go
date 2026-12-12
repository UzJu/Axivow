package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/authorization"
)

var (
	// ErrDuplicateAction 表示组织内 idempotency_key 已被另一个 action 使用。
	// 调用方不得把它当作幂等成功返回旧 action；参数/目标不同必须使用新的 key。
	ErrDuplicateAction = errors.New("runtime: duplicate action idempotency key")
	// ErrActionTerminal 表示动作已处于终态（或已执行中）不能取消。
	ErrActionTerminal = errors.New("runtime: action is terminal or not cancellable")
)

// ActionDeniedError 是授权判定为 deny 时返回的错误。ReasonCode 来自
// authorization.Decision，HTTP 层只做状态码映射，不重新解释规则。
type ActionDeniedError struct {
	ReasonCode string
}

func (e *ActionDeniedError) Error() string {
	if e == nil || e.ReasonCode == "" {
		return "runtime: action denied"
	}
	return fmt.Sprintf("runtime: action denied: %s", e.ReasonCode)
}

// CreateResult 是创建 intent 的结果。授权通过的动作直接以 approved 创建。
type CreateResult struct {
	Action Action
}

// ActionListFilter 是控制动作列表过滤条件。store 在 SQL 中应用全部条件
// （Statuses 多值之间是 OR），cursor 是 `ORDER BY id` 的 keyset 边界，
// 因此筛选后仍按 limit 分页，不会出现“有筛选时一页远少于 limit”。
type ActionListFilter struct {
	Statuses   []ActionStatus
	Type       string
	TargetType string
	TargetID   string
	CommandID  string
	Cursor     string
	Limit      int
}

// ActionService 编排授权和动作状态机。它不读取 detection finding 或
// verdict：检测结论不能改变授权结果。
type ActionService struct {
	store     Store
	evaluator *authorization.Evaluator
	now       func() time.Time
}

// ActionServiceOption 配置动作服务。
type ActionServiceOption func(*ActionService)

// WithActionClock 注入时钟，测试用；生产环境使用系统时钟。
func WithActionClock(now func() time.Time) ActionServiceOption {
	return func(s *ActionService) {
		if now != nil {
			s.now = now
		}
	}
}

// NewActionService 构造动作用例服务。
func NewActionService(store Store, evaluator *authorization.Evaluator, opts ...ActionServiceOption) *ActionService {
	s := &ActionService{store: store, evaluator: evaluator, now: time.Now}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

type intentActionMapping struct {
	action   authorization.Action
	resource authorization.ResourceType
}

// mapIntentAction 把产品无关的 intent 映射到授权动作和资源类型。
// kill_switch 按目标拆分，避免一个笼统的 kill 权限覆盖所有目标类型。
func mapIntentAction(intent ActionIntent) (intentActionMapping, error) {
	switch strings.TrimSpace(intent.Type) {
	case "kill_switch":
		switch strings.TrimSpace(intent.TargetType) {
		case "endpoint":
			return intentActionMapping{action: authorization.ActionRuntimeKillEndpoint, resource: authorization.ResourceEndpoint}, nil
		case "session":
			return intentActionMapping{action: authorization.ActionRuntimeKillSession, resource: authorization.ResourceSession}, nil
		case "agent":
			return intentActionMapping{action: authorization.ActionRuntimeKillAgent, resource: authorization.ResourceAgentInstallation}, nil
		}
	case "uninstall":
		return intentActionMapping{action: authorization.ActionEndpointUninstall, resource: authorization.ResourceEndpoint}, nil
	case "scan":
		return intentActionMapping{action: authorization.ActionEndpointScan, resource: authorization.ResourceEndpoint}, nil
	case "recover":
		return intentActionMapping{action: authorization.ActionRecover, resource: authorization.ResourceControlAction}, nil
	}
	return intentActionMapping{}, fmt.Errorf("%w: 未注册的动作类型/目标组合 %s/%s", ErrInvalidIntent, intent.Type, intent.TargetType)
}

// requiredCapabilityFallback mirrors authorization.actionSpecs' capability gate.
func requiredCapabilityFallback(action authorization.Action) string {
	switch action {
	case authorization.ActionRuntimeKillSession:
		return "kill:session"
	case authorization.ActionRuntimeKillAgent, authorization.ActionRuntimeKillEndpoint:
		return "os:process:enumerate"
	case authorization.ActionEndpointUninstall:
		return "agent:uninstall"
	case authorization.ActionEndpointScan:
		return "agent:scan"
	default:
		return ""
	}
}

func obligationCapability(obligations []authorization.Obligation) string {
	for _, obligation := range obligations {
		if obligation.RequiredCapability != "" {
			return obligation.RequiredCapability
		}
	}
	return ""
}

func actorTypeFor(principal authorization.Principal) string {
	switch principal.Kind {
	case authorization.PrincipalUser:
		return "user"
	case authorization.PrincipalAgent:
		return "agent"
	case authorization.PrincipalSystem:
		return "system"
	default:
		return ""
	}
}

func actorIDFor(principal authorization.Principal) string {
	switch principal.Kind {
	case authorization.PrincipalUser:
		return principal.UserID
	case authorization.PrincipalAgent:
		if principal.AgentID != "" {
			return principal.AgentID
		}
		return principal.InstallationID
	case authorization.PrincipalSystem:
		return "system"
	default:
		return ""
	}
}

func (s *ActionService) actor(principal authorization.Principal) (string, string) {
	return actorTypeFor(principal), actorIDFor(principal)
}

// Create 校验 intent、执行授权判定，并按 allow / deny 创建 action。deny 不
// 创建任何记录；幂等键冲突返回 ErrDuplicateAction。
//
// 恢复动作不能经通用 intent 创建：它必须引用原动作、解析所属端点并推进原
// 动作状态机，只能由 Recover 产生。否则会创建一条没有 original_action_id
// 的孤立恢复命令。
func (s *ActionService) Create(ctx context.Context, principal authorization.Principal, intent ActionIntent) (CreateResult, error) {
	if strings.EqualFold(strings.TrimSpace(intent.Type), "recover") {
		return CreateResult{}, fmt.Errorf("%w: 恢复动作必须通过 Recover 服务创建", ErrInvalidIntent)
	}
	if err := intent.Validate(); err != nil {
		return CreateResult{}, err
	}
	mapping, err := mapIntentAction(intent)
	if err != nil {
		return CreateResult{}, err
	}
	if principal.OrgID == "" {
		return CreateResult{}, &ActionDeniedError{ReasonCode: authorization.ReasonOrgMissing}
	}
	if s.store == nil {
		return CreateResult{}, errors.New("runtime: action store unavailable")
	}
	if s.evaluator == nil {
		return CreateResult{}, &ActionDeniedError{ReasonCode: "authorization_unavailable"}
	}

	now := s.now().UTC()
	expires := now.Add(DefaultActionIntentTTL)
	if intent.ExpiresAt != nil {
		if !intent.ExpiresAt.After(now) {
			return CreateResult{}, fmt.Errorf("%w: expires_at 必须晚于当前时间", ErrInvalidIntent)
		}
		if intent.ExpiresAt.After(now.Add(MaxActionIntentTTL)) {
			return CreateResult{}, fmt.Errorf("%w: expires_at 超过 %s", ErrInvalidIntent, MaxActionIntentTTL)
		}
		expires = intent.ExpiresAt.UTC()
	}

	principalID := actorIDFor(principal)
	if principalID == "" {
		principalID = strings.TrimSpace(intent.RequestedBy)
	}
	if principalID == "" {
		return CreateResult{}, &ActionDeniedError{ReasonCode: authorization.ReasonPrincipalKindUnknown}
	}

	// 目标解析：session/agent 必须先落到本组织的端点与可投递 ID；解析结果
	// 参与后续授权与参数哈希（例如会话的 native_session_id/product）。
	resolvedIntent, authTargetID, err := s.resolveSingleTarget(ctx, principal.OrgID, intent)
	if err != nil {
		return CreateResult{}, err
	}
	intent = resolvedIntent
	resourceID := strings.TrimSpace(intent.TargetID)
	if authTargetID != "" {
		resourceID = authTargetID
	}

	resource := authorization.Resource{
		Type:       mapping.resource,
		ID:         resourceID,
		OwnerOrgID: principal.OrgID,
	}
	decision := s.evaluator.Evaluate(ctx, principal, mapping.action, resource)
	switch decision.Effect {
	case authorization.EffectDeny:
		return CreateResult{}, &ActionDeniedError{ReasonCode: decision.ReasonCode}
	case authorization.EffectAllow:
		return s.createApproved(ctx, principal, principalID, intent, mapping, decision, expires)
	default:
		// 未知判定一律 fail closed。
		return CreateResult{}, &ActionDeniedError{ReasonCode: "unknown_effect"}
	}
}

func (s *ActionService) createApproved(
	ctx context.Context,
	principal authorization.Principal,
	principalID string,
	intent ActionIntent,
	mapping intentActionMapping,
	decision authorization.Decision,
	expires time.Time,
) (CreateResult, error) {
	intentHash, err := intent.IntentHash()
	if err != nil {
		return CreateResult{}, fmt.Errorf("%w: %v", ErrInvalidIntent, err)
	}
	capability := obligationCapability(decision.Obligations)
	if capability == "" {
		capability = requiredCapabilityFallback(mapping.action)
	}
	actorType, actorID := s.actor(principal)
	if actorID == "" {
		actorID = principalID
	}
	action := Action{
		Type:               strings.TrimSpace(intent.Type),
		TargetType:         strings.TrimSpace(intent.TargetType),
		TargetID:           strings.TrimSpace(intent.TargetID),
		Status:             ActionApproved,
		Reason:             strings.TrimSpace(intent.Reason),
		IdempotencyKey:     strings.TrimSpace(intent.IdempotencyKey),
		Parameters:         cloneParameters(intent.Parameters),
		IntentHash:         intentHash,
		ExpiresAt:          &expires,
		RequiredCapability: capability,
		CreatedByActorType: actorType,
		CreatedByActorID:   actorID,
	}
	created, err := s.store.CreateAction(ctx, principal.OrgID, action)
	if err != nil {
		if errors.Is(err, ErrDuplicateAction) || isDuplicateIdempotencyError(err) {
			return CreateResult{}, fmt.Errorf("%w: %s", ErrDuplicateAction, action.IdempotencyKey)
		}
		return CreateResult{}, err
	}
	return CreateResult{Action: created}, nil
}

func isDuplicateIdempotencyError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "重复的幂等键") || strings.Contains(message, "idempotency")
}

func cloneParameters(params map[string]string) map[string]string {
	if len(params) == 0 {
		return nil
	}
	out := make(map[string]string, len(params))
	for key, value := range params {
		out[key] = value
	}
	return out
}

// Cancel 授权 action:cancel，并把非终态动作迁移到 cancelled。已终态或已进入
// 执行链的动作返回 ErrActionTerminal；状态竞争返回 store 的冲突错误。
func (s *ActionService) Cancel(ctx context.Context, principal authorization.Principal, actionID, reason string) (Action, error) {
	actionID = strings.TrimSpace(actionID)
	reason = strings.TrimSpace(reason)
	if actionID == "" {
		return Action{}, fmt.Errorf("%w: action id 不能为空", ErrInvalidIntent)
	}
	if reason == "" {
		return Action{}, fmt.Errorf("%w: reason 必填", ErrInvalidIntent)
	}
	if len(reason) > MaxActionIntentReasonLength {
		return Action{}, fmt.Errorf("%w: reason 超过 %d 字符", ErrInvalidIntent, MaxActionIntentReasonLength)
	}
	if principal.OrgID == "" {
		return Action{}, &ActionDeniedError{ReasonCode: authorization.ReasonOrgMissing}
	}
	if s.store == nil {
		return Action{}, errors.New("runtime: action store unavailable")
	}
	if s.evaluator == nil {
		return Action{}, &ActionDeniedError{ReasonCode: "authorization_unavailable"}
	}
	decision := s.evaluator.Evaluate(ctx, principal, authorization.ActionCancel, authorization.Resource{
		Type:       authorization.ResourceControlAction,
		ID:         actionID,
		OwnerOrgID: principal.OrgID,
	})
	if decision.Effect != authorization.EffectAllow {
		return Action{}, &ActionDeniedError{ReasonCode: decision.ReasonCode}
	}

	current, err := s.store.GetAction(ctx, principal.OrgID, actionID)
	if err != nil {
		return Action{}, err
	}
	if current.Status == ActionCancelled || !CanTransitionAction(current.Type, current.Status, ActionCancelled) {
		return Action{}, fmt.Errorf("%w: 当前状态 %s", ErrActionTerminal, current.Status)
	}
	actorType, actorID := s.actor(principal)
	updated, err := s.store.TransitionAction(ctx, principal.OrgID, actionID, current.Status, ActionCancelled, actorType, actorID, reason, nil)
	if err != nil {
		return Action{}, err
	}
	return updated, nil
}

// Get 返回单个动作及其不可变事件时间线，全部按组织作用域读取。
func (s *ActionService) Get(ctx context.Context, orgID, actionID string) (Action, []ActionEvent, error) {
	if s.store == nil {
		return Action{}, nil, errors.New("runtime: action store unavailable")
	}
	action, err := s.store.GetAction(ctx, orgID, actionID)
	if err != nil {
		return Action{}, nil, err
	}
	events, err := s.store.ListActionEvents(ctx, orgID, actionID)
	if err != nil {
		return Action{}, nil, err
	}
	return action, events, nil
}

// List 返回满足过滤条件的分页动作。所有条件都在 store 的 SQL 中生效
// （status 多值为 OR），cursor 是 `ORDER BY id` 的 keyset 边界，因此除末页
// 外每页都返回 limit 条；调用方用 next_cursor 继续翻页。
func (s *ActionService) List(ctx context.Context, orgID string, filter ActionListFilter) ([]Action, string, error) {
	if s.store == nil {
		return nil, "", errors.New("runtime: action store unavailable")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	filter.Limit = limit
	if len(filter.Statuses) > 0 {
		statuses := make([]ActionStatus, 0, len(filter.Statuses))
		seen := make(map[ActionStatus]struct{}, len(filter.Statuses))
		for _, status := range filter.Statuses {
			canonical := CanonicalActionStatus(status)
			if canonical == "" {
				continue
			}
			if _, ok := seen[canonical]; ok {
				continue
			}
			seen[canonical] = struct{}{}
			statuses = append(statuses, canonical)
		}
		filter.Statuses = statuses
	}
	return s.store.ListActions(ctx, orgID, filter)
}
