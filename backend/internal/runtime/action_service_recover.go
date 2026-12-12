package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/authorization"
)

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
// 直接改成 recovered。它复用 Create 的授权门禁：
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
	case authorization.EffectAllow:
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
	}
	if err != nil {
		return CreateResult{}, err
	}

	// The original action moves to recovery_requested only after the recovery
	// command exists; it must never be presented as recovered before the Agent
	// confirms.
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
