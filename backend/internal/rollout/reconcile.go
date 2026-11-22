package rollout

import (
	"context"
	"errors"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// offeredReconcileLimit 限制单轮要收敛的 offered target 数，避免一次扫描
// 占用过长时间；剩余目标在下一轮继续处理。
const offeredReconcileLimit = 200

// ReconcileCandidate 是一个可以安全收敛的 offered target：关联的 upgrade
// action 从未投递，且计划已终态或 offer TTL 已过。
type ReconcileCandidate struct {
	OrgID         string
	RolloutID     string
	TargetID      string
	RolloutStatus string
	PauseReason   string
}

// ReconcileStore 是 offered target 收敛所需的跨组织候选查询端口，由
// backend/internal/storage/postgres.Store 实现。
type ReconcileStore interface {
	// ListOfferedTargetCandidates 只返回 status='offered'、关联 action 从未
	// 投递（delivered_at IS NULL 且仍处于未下发状态），并且计划已终态或
	// offered_at + offerTTL < now 的 target。
	ListOfferedTargetCandidates(ctx context.Context, now time.Time, offerTTL time.Duration, limit int) ([]ReconcileCandidate, error)
}

// AbortStore 让 Abort 同步收敛从未投递的 offered target；仍在投递中的
// target 留给 ReconcileOfferedTargets 按 TTL 处理。
type AbortStore interface {
	// SkipUndeliveredOfferedTargets 把计划中 status='offered' 且关联 action
	// 从未投递的 target 以 From=offered 条件更新为 skipped，返回更新数。
	SkipUndeliveredOfferedTargets(ctx context.Context, orgID, rolloutID string) (int, error)
}

// WithReconcileStore 显式注入 offered target 候选查询存储；生产由 NewService
// 自动从 store 能力注入，测试可覆盖。
func WithReconcileStore(store ReconcileStore) Option {
	return func(s *Service) {
		s.reconcile = store
	}
}

// WithAbortStore 显式注入中止时跳过未投递 offered target 的存储；生产由
// NewService 自动从 store 能力注入，测试可覆盖。
func WithAbortStore(store AbortStore) Option {
	return func(s *Service) {
		s.abortStore = store
	}
}

// WithUpgradeOfferTTL 设置物化 action 的截止时间与 offered target 的收敛
// 阈值；非正值忽略，默认 24h（与 agent.upgrade_offer_ttl 默认值一致）。
func WithUpgradeOfferTTL(d time.Duration) Option {
	return func(s *Service) {
		if d > 0 {
			s.upgradeOfferTTL = d
		}
	}
}

// ReconcileOfferedTargets 把永远无法投递的 offered target 收敛为 skipped，
// 释放端点的活动 target 唯一索引占用：
//   - 计划已终态（completed/aborted/rolled_back），或
//   - offered_at + upgradeOfferTTL < now。
//
// 迁移使用 From=offered 的 CAS；并发 Worker 或 Agent 回报造成状态变化时返回
// 冲突，按 no-op 处理，下一轮重试。返回本轮成功跳过的 target 数。
func (s *Service) ReconcileOfferedTargets(ctx context.Context, now time.Time) (int, error) {
	if s.reconcile == nil {
		return 0, ErrReconcileUnavailable
	}
	candidates, err := s.reconcile.ListOfferedTargetCandidates(ctx, now.UTC(), s.upgradeOfferTTL, offeredReconcileLimit)
	if err != nil {
		return 0, err
	}
	skipped := 0
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return skipped, err
		}
		status := inventory.RolloutStatus(c.RolloutStatus)
		err := s.store.ApplyRolloutTransition(ctx, c.OrgID, inventory.RolloutTransition{
			RolloutID: c.RolloutID, From: status, To: status, PauseReason: c.PauseReason,
			Targets: []inventory.TargetTransition{{
				TargetID: c.TargetID,
				From:     inventory.RolloutTargetOffered,
				To:       inventory.RolloutTargetSkipped,
			}},
		})
		switch {
		case err == nil:
			skipped++
		case errors.Is(err, inventory.ErrRolloutStateConflict):
			// 并发扫描已收敛或计划状态已变化；下一轮重新评估。
		default:
			return skipped, err
		}
	}
	return skipped, nil
}
