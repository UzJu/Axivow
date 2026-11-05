package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/authorization"
)

// Kill Switch 目标类型：单个 endpoint/session/agent，或按设备组批量展开。
const (
	TargetTypeEndpoint      = "endpoint"
	TargetTypeSession       = "session"
	TargetTypeAgent         = "agent"
	TargetTypeEndpointGroup = "endpoint_group"
	TargetTypeDeviceGroup   = "device_group"
)

// MaxActionBatchTargets 是单次批量展开的端点数上限。超过上限的请求必须被
// 明确拒绝，不能静默截断目标。
const MaxActionBatchTargets = 500

var (
	// ErrInvalidActionTarget 表示目标无法解析到本组织的可投递对象（不存在、
	// 跨组织或缺少必要标识）。调用方应映射为 4xx，而不是 500。
	ErrInvalidActionTarget = errors.New("runtime: invalid action target")
	// ErrEmptyActionBatch 表示批量目标展开后没有端点；不得创建空批次。
	ErrEmptyActionBatch = errors.New("runtime: action batch has no targets")
	// ErrActionBatchTooLarge 表示批量展开超过 MaxActionBatchTargets。
	ErrActionBatchTooLarge = errors.New("runtime: action batch exceeds target limit")
)

// ActionTarget 是目标解析后的投递/授权信息。
type ActionTarget struct {
	// TargetType/TargetID 是持久化到 action 的目标字段。session 的 TargetID
	// 是内部会话 ID；agent 保留调用方提供的 installation/instance ID。
	TargetType string
	TargetID   string
	EndpointID string
	// InstallationID 是授权使用的安装实例 ID。agent 目标以 native instance
	// ID 指定时，由解析层补出所属 installation。
	InstallationID string
	AgentProduct   string
	// NativeSessionID 是发给 Agent 的产品原生会话 ID。
	NativeSessionID string
}

// ActionTargetResolver 把 session/agent/endpoint 目标解析为本组织内的可投递
// 对象。实现必须按组织过滤；不存在或跨组织时返回 ErrNotFound。
type ActionTargetResolver interface {
	ResolveActionTarget(ctx context.Context, orgID, targetType, targetID string) (ActionTarget, error)
	// ListActionTargets 展开 endpoint_group/device_group 的端点集合。
	ListActionTargets(ctx context.Context, orgID, targetType, targetID string) ([]ActionTarget, error)
}

// ActionBatch 是组织级批量动作的父记录。每个端点对应一个独立子 action，
// 子 action 通过 ParentBatchID 关联本行并独立流转状态/事件。
type ActionBatch struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"-"`
	ActionType     string    `json:"action_type"`
	TargetType     string    `json:"target_type"`
	TargetCount    int       `json:"target_count"`
	Status         string    `json:"status"`
	CreatedBy      string    `json:"created_by,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// ActionBatchResult 是批量创建结果。所有子 action 共享同一个（最多一个）
// ApprovalRequest；审批激活会按 approval_request_id 更新全部 pending action。
type ActionBatchResult struct {
	Batch           ActionBatch
	Actions         []Action
	ApprovalRequest *approval.Request
	PendingApproval bool
}

// ActionBatchStore 在一个事务内写入父批次和全部子 action。任一子 action
// 幂等键冲突时必须整体回滚；不得留下空批次或部分批次。
type ActionBatchStore interface {
	CreateActionBatch(ctx context.Context, orgID string, batch ActionBatch, actions []Action) (ActionBatch, []Action, error)
}

// validateBatchIntent 校验 kill_switch 的组目标。ActionIntent.Validate 的
// 允许列表只覆盖单目标，因此组目标在这里独立校验。
func validateBatchIntent(intent ActionIntent) error {
	if strings.TrimSpace(intent.Type) != "kill_switch" {
		return fmt.Errorf("%w: 批量展开只支持 kill_switch", ErrInvalidIntent)
	}
	targetType := strings.TrimSpace(intent.TargetType)
	if targetType != TargetTypeEndpointGroup && targetType != TargetTypeDeviceGroup {
		return fmt.Errorf("%w: 批量展开的目标类型必须是 endpoint_group 或 device_group", ErrInvalidIntent)
	}
	if strings.TrimSpace(intent.TargetID) == "" {
		return fmt.Errorf("%w: target_id 不能为空", ErrInvalidIntent)
	}
	if len(strings.TrimSpace(intent.TargetID)) > MaxActionIntentTargetIDLength {
		return fmt.Errorf("%w: target_id 超过 %d 字符", ErrInvalidIntent, MaxActionIntentTargetIDLength)
	}
	if strings.TrimSpace(intent.IdempotencyKey) == "" {
		return fmt.Errorf("%w: idempotency_key 必填", ErrInvalidIntent)
	}
	if len(strings.TrimSpace(intent.IdempotencyKey)) > MaxActionIntentIdempotencyKey {
		return fmt.Errorf("%w: idempotency_key 超过 %d 字符", ErrInvalidIntent, MaxActionIntentIdempotencyKey)
	}
	reason := strings.TrimSpace(intent.Reason)
	if reason == "" {
		return fmt.Errorf("%w: reason 必填", ErrInvalidIntent)
	}
	if len(reason) > MaxActionIntentReasonLength {
		return fmt.Errorf("%w: reason 超过 %d 字符", ErrInvalidIntent, MaxActionIntentReasonLength)
	}
	return validateParameters(intent.Parameters)
}

// CreateBatch 展开组目标并按端点创建子 action。授权按每个端点独立判定：
// 任一目标被 deny 时整批拒绝且不落库；需要审批时只创建一个共享审批申请。
// 同一 idempotency_key 重试会因派生子键冲突返回 ErrDuplicateAction。
func (s *ActionService) CreateBatch(ctx context.Context, principal authorization.Principal, intent ActionIntent) (ActionBatchResult, error) {
	if err := validateBatchIntent(intent); err != nil {
		return ActionBatchResult{}, err
	}
	if principal.OrgID == "" {
		return ActionBatchResult{}, &ActionDeniedError{ReasonCode: authorization.ReasonOrgMissing}
	}
	if s.store == nil {
		return ActionBatchResult{}, errors.New("runtime: action store unavailable")
	}
	if s.evaluator == nil {
		return ActionBatchResult{}, &ActionDeniedError{ReasonCode: "authorization_unavailable"}
	}
	resolver, ok := s.store.(ActionTargetResolver)
	if !ok {
		return ActionBatchResult{}, fmt.Errorf("%w: 存储层不支持目标展开", ErrInvalidActionTarget)
	}
	batchStore, ok := s.store.(ActionBatchStore)
	if !ok {
		return ActionBatchResult{}, fmt.Errorf("%w: 存储层不支持批量创建", ErrInvalidActionTarget)
	}

	targets, err := resolver.ListActionTargets(ctx, principal.OrgID, strings.TrimSpace(intent.TargetType), strings.TrimSpace(intent.TargetID))
	if err != nil {
		return ActionBatchResult{}, invalidTargetError(err)
	}
	if len(targets) == 0 {
		return ActionBatchResult{}, fmt.Errorf("%w: %w", ErrInvalidIntent, ErrEmptyActionBatch)
	}
	if len(targets) > MaxActionBatchTargets {
		return ActionBatchResult{}, fmt.Errorf("%w: %w: 目标数 %d 超过上限 %d",
			ErrInvalidIntent, ErrActionBatchTooLarge, len(targets), MaxActionBatchTargets)
	}

	now := s.now().UTC()
	expires := now.Add(DefaultActionIntentTTL)
	if intent.ExpiresAt != nil {
		if !intent.ExpiresAt.After(now) {
			return ActionBatchResult{}, fmt.Errorf("%w: expires_at 必须晚于当前时间", ErrInvalidIntent)
		}
		if intent.ExpiresAt.After(now.Add(MaxActionIntentTTL)) {
			return ActionBatchResult{}, fmt.Errorf("%w: expires_at 超过 %s", ErrInvalidIntent, MaxActionIntentTTL)
		}
		expires = intent.ExpiresAt.UTC()
	}

	principalID := actorIDFor(principal)
	if principalID == "" {
		principalID = strings.TrimSpace(intent.RequestedBy)
	}
	if principalID == "" {
		return ActionBatchResult{}, &ActionDeniedError{ReasonCode: authorization.ReasonPrincipalKindUnknown}
	}

	mapping, err := mapIntentAction(ActionIntent{Type: intent.Type, TargetType: TargetTypeEndpoint})
	if err != nil {
		return ActionBatchResult{}, err
	}

	needApproval := false
	requiredApprovals := 0
	approverRole := ""
	capability := ""
	for _, target := range targets {
		decision := s.evaluator.Evaluate(ctx, principal, mapping.action, authorization.Resource{
			Type:       mapping.resource,
			ID:         target.EndpointID,
			OwnerOrgID: principal.OrgID,
		})
		switch decision.Effect {
		case authorization.EffectDeny:
			return ActionBatchResult{}, &ActionDeniedError{ReasonCode: decision.ReasonCode}
		case authorization.EffectRequireApproval:
			if !needApproval {
				needApproval = true
				requiredApprovals, approverRole, _ = obligationApprovals(decision.Obligations)
			}
			if capability == "" {
				capability = obligationCapability(decision.Obligations)
			}
		case authorization.EffectAllow:
			if capability == "" {
				capability = obligationCapability(decision.Obligations)
			}
		default:
			return ActionBatchResult{}, &ActionDeniedError{ReasonCode: "unknown_effect"}
		}
	}
	if capability == "" {
		capability = requiredCapabilityFallback(mapping.action)
	}
	if needApproval && requiredApprovals <= 0 {
		return ActionBatchResult{}, &ActionDeniedError{ReasonCode: "approval_obligation_missing"}
	}

	params := cloneParameters(intent.Parameters)
	actorType, actorID := s.actor(principal)
	if actorID == "" {
		actorID = principalID
	}
	baseKey := strings.TrimSpace(intent.IdempotencyKey)

	var request *approval.Request
	if needApproval {
		if s.approvals == nil {
			return ActionBatchResult{}, &ActionDeniedError{ReasonCode: "approval_unavailable"}
		}
		batchIntent := intent
		batchIntent.Parameters = params
		paramsHash, err := batchIntent.ParamsHash()
		if err != nil {
			return ActionBatchResult{}, fmt.Errorf("%w: %v", ErrInvalidIntent, err)
		}
		intentHash, err := batchIntent.IntentHash()
		if err != nil {
			return ActionBatchResult{}, fmt.Errorf("%w: %v", ErrInvalidIntent, err)
		}
		requestTTL := expires.Sub(now)
		if requestTTL < time.Minute {
			requestTTL = time.Minute
		}
		if requestTTL > approval.MaxRequestTTL {
			requestTTL = approval.MaxRequestTTL
		}
		created, err := s.approvals.CreateRequest(ctx, principal.OrgID, principalID, approval.CreateInput{
			Action:            string(mapping.action),
			TargetType:        approvalScopeType(strings.TrimSpace(intent.TargetType)),
			TargetID:          approvalScopeID(strings.TrimSpace(intent.TargetType), strings.TrimSpace(intent.TargetID)),
			ParamsHash:        paramsHash,
			IntentHash:        intentHash,
			RequiredApprovals: requiredApprovals,
			ApproverRole:      approverRole,
			Reason:            strings.TrimSpace(intent.Reason),
			ExpiresIn:         requestTTL,
		})
		if err != nil {
			return ActionBatchResult{}, err
		}
		request = &created
	}

	status := ActionApproved
	if needApproval {
		status = ActionPendingApproval
	}
	children := make([]Action, 0, len(targets))
	for _, target := range targets {
		childIntent := ActionIntent{
			Type:       "kill_switch",
			TargetType: TargetTypeEndpoint,
			TargetID:   target.EndpointID,
			Parameters: params,
		}
		intentHash, err := childIntent.IntentHash()
		if err != nil {
			return ActionBatchResult{}, fmt.Errorf("%w: %v", ErrInvalidIntent, err)
		}
		child := Action{
			Type:               "kill_switch",
			TargetType:         TargetTypeEndpoint,
			TargetID:           target.EndpointID,
			Status:             status,
			Reason:             strings.TrimSpace(intent.Reason),
			IdempotencyKey:     batchChildIdempotencyKey(baseKey, target.EndpointID),
			Parameters:         cloneParameters(params),
			IntentHash:         intentHash,
			ExpiresAt:          &expires,
			RequiredCapability: capability,
			CreatedByActorType: actorType,
			CreatedByActorID:   actorID,
		}
		if request != nil {
			child.ApprovalRequestID = request.ID
		}
		children = append(children, child)
	}

	batch := ActionBatch{
		ActionType:  "kill_switch",
		TargetType:  strings.TrimSpace(intent.TargetType),
		TargetCount: len(children),
		Status:      string(status),
		CreatedBy:   principalID,
	}
	createdBatch, createdActions, err := batchStore.CreateActionBatch(ctx, principal.OrgID, batch, children)
	if err != nil {
		if errors.Is(err, ErrDuplicateAction) || isDuplicateIdempotencyError(err) {
			return ActionBatchResult{}, fmt.Errorf("%w: %s", ErrDuplicateAction, baseKey)
		}
		return ActionBatchResult{}, err
	}
	return ActionBatchResult{
		Batch:           createdBatch,
		Actions:         createdActions,
		ApprovalRequest: request,
		PendingApproval: needApproval,
	}, nil
}

// batchChildIdempotencyKey 派生每个端点唯一、可重放的子动作幂等键。重试同一
// 批次会命中同一个子键，使事务整体回滚而不是创建第二个批次。
func batchChildIdempotencyKey(baseKey, endpointID string) string {
	sum := sha256.Sum256([]byte(endpointID))
	return baseKey + "#" + hex.EncodeToString(sum[:6])
}

// approvalScopeType 把组目标映射为审批注册表允许的目标类型。审批枚举目前
// 只有 endpoint/agent/session；组范围用 endpoint + 带前缀的 ID 显式标注，
// 避免把组 ID 冒充成真实端点。
func approvalScopeType(targetType string) string {
	if targetType == TargetTypeEndpointGroup || targetType == TargetTypeDeviceGroup {
		return TargetTypeEndpoint
	}
	return targetType
}

func approvalScopeID(targetType, targetID string) string {
	if targetType == TargetTypeEndpointGroup || targetType == TargetTypeDeviceGroup {
		return targetType + ":" + targetID
	}
	return targetID
}

// resolveSingleTarget 把单目标 intent 解析为可投递目标，并补齐 delivery 需要
// 的参数。返回的 authTargetID 用于授权资源查找：agent 目标以 native instance
// ID 指定时，需要解析到所属 installation。
func (s *ActionService) resolveSingleTarget(ctx context.Context, orgID string, intent ActionIntent) (ActionIntent, string, error) {
	switch strings.TrimSpace(intent.TargetType) {
	case TargetTypeSession:
		session, err := s.store.GetAgentSession(ctx, orgID, strings.TrimSpace(intent.TargetID))
		if err != nil {
			return ActionIntent{}, "", invalidTargetError(err)
		}
		params := cloneParameters(intent.Parameters)
		if params == nil {
			params = map[string]string{}
		}
		params["native_session_id"] = session.NativeSessionID
		if strings.TrimSpace(params["product"]) == "" {
			params["product"] = session.AgentProduct
		}
		intent.Parameters = params
		// 持久化内部会话 ID；Agent 收到的 target_id 由 delivery 使用
		// native_session_id，避免把控制面内部 UUID 暴露给端点。
		intent.TargetID = session.ID
		return intent, session.ID, nil
	case TargetTypeAgent:
		resolver, ok := s.store.(ActionTargetResolver)
		if !ok {
			return intent, strings.TrimSpace(intent.TargetID), nil
		}
		target, err := resolver.ResolveActionTarget(ctx, orgID, TargetTypeAgent, strings.TrimSpace(intent.TargetID))
		if err != nil {
			return ActionIntent{}, "", invalidTargetError(err)
		}
		params := cloneParameters(intent.Parameters)
		if target.AgentProduct != "" || target.InstallationID != "" {
			if params == nil {
				params = map[string]string{}
			}
			if target.AgentProduct != "" && strings.TrimSpace(params["product"]) == "" {
				params["product"] = target.AgentProduct
			}
		}
		// A product-native instance id is not globally unique. Persist the
		// resolved installation in parameters so delivery can prove the target
		// endpoint without trusting an ambiguous instance string.
		if target.InstallationID != "" {
			params["agent_installation_id"] = target.InstallationID
		}
		intent.Parameters = params
		authID := strings.TrimSpace(target.InstallationID)
		if authID == "" {
			authID = strings.TrimSpace(intent.TargetID)
		}
		return intent, authID, nil
	case TargetTypeEndpoint:
		// Endpoint existence, ownership and capability are already enforced by
		// the authorization evaluator; no duplicate target lookup is needed.
		return intent, strings.TrimSpace(intent.TargetID), nil
	default:
		return intent, strings.TrimSpace(intent.TargetID), nil
	}
}

func invalidTargetError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: %w: 目标不存在或不属于当前组织", ErrInvalidIntent, ErrInvalidActionTarget)
	}
	return fmt.Errorf("%w: %w: %v", ErrInvalidIntent, ErrInvalidActionTarget, err)
}
