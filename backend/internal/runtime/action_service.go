package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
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

// CreateResult 是创建 intent 的结果。PendingApproval 为 true 时 action 处于
// pending_approval，ApprovalRequest 是同一事务语义下创建的审批申请。
type CreateResult struct {
	Action          Action
	ApprovalRequest *approval.Request
	PendingApproval bool
}

// ActionListFilter 是控制动作列表过滤条件。store 当前只支持 org + cursor +
// limit，其余条件在返回页内过滤；cursor 仍指向 store 的原始页边界。
type ActionListFilter struct {
	Statuses          []ActionStatus
	Type              string
	TargetType        string
	TargetID          string
	ApprovalRequestID string
	CommandID         string
	Cursor            string
	Limit             int
}

// ActionService 编排授权、审批和动作状态机。它不读取 detection finding 或
// verdict：检测结论不能改变授权结果。
type ActionService struct {
	store     Store
	evaluator *authorization.Evaluator
	approvals approval.Service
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
func NewActionService(store Store, evaluator *authorization.Evaluator, approvals approval.Service, opts ...ActionServiceOption) *ActionService {
	s := &ActionService{store: store, evaluator: evaluator, approvals: approvals, now: time.Now}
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
// The evaluator only attaches RequiredCapability to require_approval
// obligations; allow decisions currently omit it, so the service keeps an
// explicit fallback instead of assuming the endpoint can execute the action.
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

func obligationApprovals(obligations []authorization.Obligation) (int, string, bool) {
	for _, obligation := range obligations {
		if obligation.RequiredApprovals > 0 {
			return obligation.RequiredApprovals, obligation.ApproverRole, true
		}
	}
	return 0, "", false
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

// Create 校验 intent、执行授权判定，并按 allow / require_approval / deny 创建
// action。deny 不创建任何记录；幂等键冲突返回 ErrDuplicateAction。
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
	case authorization.EffectRequireApproval:
		return s.createPendingApproval(ctx, principal, principalID, intent, mapping, decision, now, expires)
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

func (s *ActionService) createPendingApproval(
	ctx context.Context,
	principal authorization.Principal,
	principalID string,
	intent ActionIntent,
	mapping intentActionMapping,
	decision authorization.Decision,
	now, expires time.Time,
) (CreateResult, error) {
	if s.approvals == nil {
		return CreateResult{}, &ActionDeniedError{ReasonCode: "approval_unavailable"}
	}
	required, approverRole, ok := obligationApprovals(decision.Obligations)
	if !ok {
		return CreateResult{}, &ActionDeniedError{ReasonCode: "approval_obligation_missing"}
	}
	paramsHash, err := intent.ParamsHash()
	if err != nil {
		return CreateResult{}, fmt.Errorf("%w: %v", ErrInvalidIntent, err)
	}
	intentHash, err := intent.IntentHash()
	if err != nil {
		return CreateResult{}, fmt.Errorf("%w: %v", ErrInvalidIntent, err)
	}

	approvalTargetType, approvalTargetID, err := s.approvalTarget(ctx, principal.OrgID, intent)
	if err != nil {
		return CreateResult{}, err
	}
	requestTTL := expires.Sub(now)
	if requestTTL < time.Minute {
		requestTTL = time.Minute
	}
	if requestTTL > approval.MaxRequestTTL {
		requestTTL = approval.MaxRequestTTL
	}
	req, err := s.approvals.CreateRequest(ctx, principal.OrgID, principalID, approval.CreateInput{
		Action:            string(mapping.action),
		TargetType:        approvalTargetType,
		TargetID:          approvalTargetID,
		ParamsHash:        paramsHash,
		IntentHash:        intentHash,
		RequiredApprovals: required,
		ApproverRole:      approverRole,
		Reason:            strings.TrimSpace(intent.Reason),
		ExpiresIn:         requestTTL,
	})
	if err != nil {
		return CreateResult{}, err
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
		Status:             ActionPendingApproval,
		Reason:             strings.TrimSpace(intent.Reason),
		IdempotencyKey:     strings.TrimSpace(intent.IdempotencyKey),
		Parameters:         cloneParameters(intent.Parameters),
		IntentHash:         intentHash,
		ExpiresAt:          &expires,
		ApprovalRequestID:  req.ID,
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
	// 存储层尚未持久化 approval_request_id（P0.4 列为 additive 扩展）；返回
	// 对象保留链接，GET 需要等存储适配补齐后才可读到同一字段。
	if created.ApprovalRequestID == "" {
		created.ApprovalRequestID = req.ID
	}
	return CreateResult{Action: created, ApprovalRequest: &req, PendingApproval: true}, nil
}

// approvalTarget 把 recover 的 action 目标解析为审批允许的 endpoint/agent/
// session 目标；审批注册表不接受 "action" 目标类型。
func (s *ActionService) approvalTarget(ctx context.Context, orgID string, intent ActionIntent) (string, string, error) {
	if strings.TrimSpace(intent.TargetType) != "action" {
		return strings.TrimSpace(intent.TargetType), strings.TrimSpace(intent.TargetID), nil
	}
	original, err := s.store.GetAction(ctx, orgID, strings.TrimSpace(intent.TargetID))
	if err != nil {
		return "", "", err
	}
	switch original.TargetType {
	case "endpoint", "agent", "session":
		return original.TargetType, original.TargetID, nil
	default:
		return "", "", fmt.Errorf("%w: recover 目标动作的 target_type %q 不能用于审批", ErrInvalidIntent, original.TargetType)
	}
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
		if decision.Effect == authorization.EffectRequireApproval {
			return Action{}, &ActionDeniedError{ReasonCode: decision.ReasonCode}
		}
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

// recoverableActionStatuses are the original-action outcomes that may be
// recovered. A verified action is deliberately excluded until its recovery
// semantics are defined separately; it is stronger evidence, not a request.
var recoverableActionStatuses = map[ActionStatus]struct{}{
	ActionSucceeded:   {},
	ActionPartial:     {},
	ActionFailed:      {},
	ActionUnsupported: {},
	ActionExpired:     {},
}

func isRecoverableActionStatus(status ActionStatus) bool {
	_, ok := recoverableActionStatuses[CanonicalActionStatus(status)]
	return ok
}

// Recover 为原动作创建一条新的 endpoint 级恢复命令，而不是把数据库状态
// 直接改成 recovered。它复用 Create 的授权/审批门禁：
//   - 只允许终态 succeeded/partial/failed/unsupported/expired 作为原动作；
//   - 授权判定为 action:recover，资源是原动作（Evaluator 校验组织归属）；
//   - 新动作 target 是原动作解析出的端点，parameters 记录原动作标识；
//   - 原动作在恢复命令创建后进入 recovery_requested；只有 Agent 回执才能
//     把它推进到 recovering/recovered。
func (s *ActionService) Recover(ctx context.Context, principal authorization.Principal, actionID, reason, idempotencyKey string) (CreateResult, error) {
	actionID = strings.TrimSpace(actionID)
	reason = strings.TrimSpace(reason)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if actionID == "" {
		return CreateResult{}, fmt.Errorf("%w: action id 不能为空", ErrInvalidIntent)
	}
	if reason == "" {
		return CreateResult{}, fmt.Errorf("%w: reason 必填", ErrInvalidIntent)
	}
	if len(reason) > MaxActionIntentReasonLength {
		return CreateResult{}, fmt.Errorf("%w: reason 超过 %d 字符", ErrInvalidIntent, MaxActionIntentReasonLength)
	}
	if idempotencyKey == "" {
		return CreateResult{}, fmt.Errorf("%w: idempotency_key 必填", ErrInvalidIntent)
	}
	if len(idempotencyKey) > MaxActionIntentIdempotencyKey {
		return CreateResult{}, fmt.Errorf("%w: idempotency_key 超过 %d 字符", ErrInvalidIntent, MaxActionIntentIdempotencyKey)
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

	original, err := s.store.GetAction(ctx, principal.OrgID, actionID)
	if err != nil {
		return CreateResult{}, err
	}
	if !isRecoverableActionStatus(original.Status) {
		return CreateResult{}, fmt.Errorf("%w: 原动作状态 %s 不可恢复", ErrActionTerminal, original.Status)
	}

	endpointID, err := s.recoverEndpoint(ctx, principal.OrgID, original)
	if err != nil {
		return CreateResult{}, err
	}

	decision := s.evaluator.Evaluate(ctx, principal, authorization.ActionRecover, authorization.Resource{
		Type:       authorization.ResourceControlAction,
		ID:         original.ID,
		OwnerOrgID: principal.OrgID,
	})
	switch decision.Effect {
	case authorization.EffectDeny:
		return CreateResult{}, &ActionDeniedError{ReasonCode: decision.ReasonCode}
	case authorization.EffectAllow, authorization.EffectRequireApproval:
		// Supported below; unknown effects fail closed.
	default:
		return CreateResult{}, &ActionDeniedError{ReasonCode: "unknown_effect"}
	}

	principalID := actorIDFor(principal)
	if principalID == "" {
		principalID = strings.TrimSpace(original.CreatedByActorID)
	}
	if principalID == "" {
		return CreateResult{}, &ActionDeniedError{ReasonCode: authorization.ReasonPrincipalKindUnknown}
	}

	now := s.now().UTC()
	expires := now.Add(DefaultActionIntentTTL)
	intent := ActionIntent{
		Type:       "recover",
		TargetType: TargetTypeEndpoint,
		TargetID:   endpointID,
		Parameters: map[string]string{
			"original_action_id":   original.ID,
			"original_target_type": original.TargetType,
			"original_target_id":   original.TargetID,
		},
		Reason:         reason,
		IdempotencyKey: idempotencyKey,
		RequestedBy:    principalID,
	}
	mapping := intentActionMapping{action: authorization.ActionRecover, resource: authorization.ResourceControlAction}

	var result CreateResult
	switch decision.Effect {
	case authorization.EffectAllow:
		result, err = s.createApproved(ctx, principal, principalID, intent, mapping, decision, expires)
	case authorization.EffectRequireApproval:
		result, err = s.createPendingApproval(ctx, principal, principalID, intent, mapping, decision, now, expires)
	}
	if err != nil {
		return CreateResult{}, err
	}

	// The original action moves to recovery_requested only after the recovery
	// command exists. A pending approval is still a requested recovery; it must
	// never be presented as recovered before the Agent confirms.
	actorType, actorID := s.actor(principal)
	if actorID == "" {
		actorID = principalID
	}
	if _, err := s.store.TransitionAction(ctx, principal.OrgID, original.ID, original.Status, ActionRecoveryRequested,
		actorType, actorID, reason, map[string]any{"recover_action_id": result.Action.ID}); err != nil {
		return CreateResult{}, err
	}
	return result, nil
}

// recoverEndpoint resolves the original action's target to the owning endpoint
// so the recovery command is delivered to a concrete endpoint.
func (s *ActionService) recoverEndpoint(ctx context.Context, orgID string, original Action) (string, error) {
	switch strings.TrimSpace(original.TargetType) {
	case TargetTypeEndpoint:
		endpointID := strings.TrimSpace(original.TargetID)
		if endpointID == "" {
			return "", fmt.Errorf("%w: 原动作缺少端点目标", ErrInvalidIntent)
		}
		return endpointID, nil
	case TargetTypeSession:
		session, err := s.store.GetAgentSession(ctx, orgID, strings.TrimSpace(original.TargetID))
		if err != nil {
			return "", invalidTargetError(err)
		}
		if strings.TrimSpace(session.EndpointID) == "" {
			return "", fmt.Errorf("%w: 原会话没有所属端点", ErrInvalidIntent)
		}
		return session.EndpointID, nil
	case TargetTypeAgent:
		resolver, ok := s.store.(ActionTargetResolver)
		if !ok {
			return "", fmt.Errorf("%w: %w: 存储层不支持 agent 目标解析", ErrInvalidIntent, ErrInvalidActionTarget)
		}
		target, err := resolver.ResolveActionTarget(ctx, orgID, TargetTypeAgent, strings.TrimSpace(original.TargetID))
		if err != nil {
			return "", invalidTargetError(err)
		}
		if strings.TrimSpace(target.EndpointID) == "" {
			return "", fmt.Errorf("%w: %w: 原 Agent 目标没有所属端点", ErrInvalidIntent, ErrInvalidActionTarget)
		}
		return target.EndpointID, nil
	default:
		return "", fmt.Errorf("%w: 原动作目标类型 %q 无法解析到端点", ErrInvalidIntent, original.TargetType)
	}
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

// List 透传 store 分页，再在页内应用额外过滤条件。过滤后的条目数可能少于
// limit，next_cursor 仍指向 store 页边界，调用方应继续翻页而不是补查。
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
	actions, next, err := s.store.ListActions(ctx, orgID, filter.Cursor, limit)
	if err != nil {
		return nil, "", err
	}
	statuses := make(map[ActionStatus]bool, len(filter.Statuses))
	for _, status := range filter.Statuses {
		statuses[CanonicalActionStatus(status)] = true
	}
	out := make([]Action, 0, len(actions))
	for _, action := range actions {
		if !matchActionFilter(action, filter, statuses) {
			continue
		}
		out = append(out, action)
	}
	return out, next, nil
}

func matchActionFilter(action Action, filter ActionListFilter, statuses map[ActionStatus]bool) bool {
	if len(statuses) > 0 && !statuses[CanonicalActionStatus(action.Status)] {
		return false
	}
	if filter.Type != "" && action.Type != filter.Type {
		return false
	}
	if filter.TargetType != "" && action.TargetType != filter.TargetType {
		return false
	}
	if filter.TargetID != "" && action.TargetID != filter.TargetID {
		return false
	}
	if filter.ApprovalRequestID != "" && action.ApprovalRequestID != filter.ApprovalRequestID {
		return false
	}
	// command_id 在当前模型中就是 action id（delivery 用 action.ID 作为
	// ControlCommand.command_id）。
	if filter.CommandID != "" && action.ID != filter.CommandID {
		return false
	}
	return true
}
