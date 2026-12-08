package rollout

import (
	"context"
	"errors"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// MaterializeResult 汇总一次物化：Created 新建 action 数，Existing 已存在
// action 的 target 数，Skipped 非 pending target 数。
type MaterializeResult struct {
	WaveSeq  int
	Created  int
	Existing int
	Skipped  int
}

// materializeActiveWave 在波次状态提交后物化当前 active 波的 pending target。
// 物化失败必须返回错误而不是静默跳过；调用方不得回滚已经提交的波次状态。
// 计划已完成（没有 active 波次）不是错误。
func (s *Service) materializeActiveWave(ctx context.Context, orgID, rolloutID string) error {
	if _, err := s.MaterializeWave(ctx, orgID, rolloutID); err != nil {
		if errors.Is(err, ErrNoActiveWave) {
			return nil
		}
		return err
	}
	return nil
}

// MaterializeWave 把当前 active 波中的 pending target 转成 runtime upgrade
// action 并回写 action_id。幂等键含 rollout_id；重复调用不产生新 action。
//
// upgrade action 不设置 RequiredCapability：升级是能力上报的引导路径，设置门禁
// 会让缺少 agent:upgrade 目录的旧 Agent 无法收到升级（与 agentgrpc/delivery.go
// 的投递注释一致）。
func (s *Service) MaterializeWave(ctx context.Context, orgID, rolloutID string) (MaterializeResult, error) {
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return MaterializeResult{}, err
	}
	if r.Status != inventory.RolloutActive {
		return MaterializeResult{}, fmt.Errorf("%w: 计划状态 %s 不物化波次", ErrInvalidTransition, r.Status)
	}
	current := activeWave(waves)
	if current == nil {
		return MaterializeResult{}, ErrNoActiveWave
	}
	targets, err := waveTargets(ctx, s.store, orgID, rolloutID, current.ID)
	if err != nil {
		return MaterializeResult{}, err
	}
	result := MaterializeResult{WaveSeq: current.Seq}
	for _, target := range targets {
		if target.Status != inventory.RolloutTargetPending || target.ActionID != "" {
			result.Skipped++
			continue
		}
		createdNow, actionID, err := s.materializeTarget(ctx, orgID, r, target)
		if err != nil {
			return MaterializeResult{}, err
		}
		marked, err := s.store.MarkTargetOffered(ctx, orgID, target.ID, actionID)
		if err != nil {
			return MaterializeResult{}, err
		}
		switch {
		case marked && createdNow:
			result.Created++
		case marked:
			result.Existing++
		default:
			// 并发物化已推进该 target，不重复计数、不重复创建 action。
			result.Skipped++
		}
	}
	return result, nil
}

// materializeTarget 创建（或回查已存在）target 的 upgrade action，返回本次是否
// 新建以及 action ID。幂等键格式固定为 upgrade-rollout-<rollout_id>-<target_id>。
func (s *Service) materializeTarget(ctx context.Context, orgID string, r inventory.AgentRollout, target inventory.RolloutTarget) (bool, string, error) {
	key := fmt.Sprintf("upgrade-rollout-%s-%s", r.ID, target.ID)
	parameters := map[string]string{
		"rollout_id":        r.ID,
		"rollout_target_id": target.ID,
		// release_version keeps the target version stable even after a status
		// transition overwrites the human-readable reason column.
		"release_version": r.TargetVersion,
	}
	// 反向计划必须把 rollback="true" 传给投递层：只有携带该参数的 v2 offer
	// 才被 Agent 的降级策略接受，普通 upgrade 仍拒绝降级。
	if r.Rollback {
		parameters["rollback"] = "true"
	}
	// 截止时间与 agent.upgrade_offer_ttl 一致：既阻止过期命令被继续投递，
	// 也让动作过期 Worker 能收敛长期未下发的 materialize 残留。
	expiresAt := s.now().UTC().Add(s.upgradeOfferTTL)
	action, err := s.store.CreateAction(ctx, orgID, runtime.Action{
		Type:           "upgrade",
		TargetType:     "endpoint",
		TargetID:       target.EndpointID,
		Status:         runtime.ActionRequested,
		Reason:         r.TargetVersion,
		IdempotencyKey: key,
		Parameters:     parameters,
		ExpiresAt:      &expiresAt,
		// system/rollout 记录计划驱动的动作来源，便于审计区分人工升级。
		CreatedByActorType: "system",
		CreatedByActorID:   "rollout",
	})
	if err == nil {
		return true, action.ID, nil
	}
	// 幂等键冲突（postgres 返回字符串错误，不是错误哨兵）时回查既有 action，
	// 覆盖“action 已建、action_id 未回写”的崩溃窗口。
	existingID, lookupErr := s.store.ActionIDByIdempotencyKey(ctx, orgID, key)
	if lookupErr != nil {
		return false, "", fmt.Errorf("创建升级动作失败: %w", err)
	}
	return false, existingID, nil
}
