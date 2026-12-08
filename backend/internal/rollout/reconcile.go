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

// ReconcileCandidate 是一个可以安全收敛的 offered target。
//
// Delivered=false：关联 action 从未投递，target 只能因计划终态或 offer TTL
// 过期而收敛为 skipped。
// Delivered=true：offer 已投递但 Agent 在 TTL 内没有回报任何结果，target
// 收敛为 failed（error_code=offer_expired），释放端点占用让波次结束；迟到的
// Agent 结果按终态幂等忽略。
type ReconcileCandidate struct {
	OrgID         string
	RolloutID     string
	TargetID      string
	RolloutStatus string
	PauseReason   string
	Delivered     bool
}

// ReconcileStore 是 offered target 收敛所需的跨组织候选查询端口，由
// backend/internal/storage/postgres.Store 实现。
type ReconcileStore interface {
	// ListOfferedTargetCandidates 只返回 status='offered' 的 target：
	//   - 关联 action 从未投递且计划已终态或 offered_at + offerTTL < now；或
	//   - 关联 action 已投递但 offered_at + offerTTL < now（无回报）。
	ListOfferedTargetCandidates(ctx context.Context, now time.Time, offerTTL time.Duration, limit int) ([]ReconcileCandidate, error)
}

// AbortStore 让 Abort 同步收敛计划中所有仍在 offered 的 target。
type AbortStore interface {
	// SkipOfferedTargets 把计划中 status='offered' 的 target 以 From=offered
	// 条件更新为 skipped，写入 error_code=rollout_aborted 与中止原因，返回
	// 更新数。已进入 acknowledged/downloading/applying 的 target 不受影响。
	SkipOfferedTargets(ctx context.Context, orgID, rolloutID, reason string) (int, error)
}

// WithReconcileStore 显式注入 offered target 候选查询存储；生产由 NewService
// 自动从 store 能力注入，测试可覆盖。
func WithReconcileStore(store ReconcileStore) Option {
	return func(s *Service) {
		s.reconcile = store
	}
}

// WithAbortStore 显式注入中止时跳过 offered target 的存储；生产由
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

// ReconcileOfferedTargets 收敛无法再完成的 offered target，释放端点的活动
// target 唯一索引占用，让波次可以结束：
//   - 关联 action 从未投递，且计划已终态（completed/aborted/rolled_back）
//     或 offered_at + upgradeOfferTTL < now → skipped；
//   - 关联 action 已投递但 offered_at + upgradeOfferTTL < now 仍无任何回报
//     → failed（error_code=offer_expired），保留“已投递但未完成”的证据。
//
// 迁移使用 From=offered 的 CAS；并发 Worker 或 Agent 回报造成状态变化时返回
// 冲突，按 no-op 处理，下一轮重试。返回本轮成功收敛的 target 数。
func (s *Service) ReconcileOfferedTargets(ctx context.Context, now time.Time) (int, error) {
	if s.reconcile == nil {
		return 0, ErrReconcileUnavailable
	}
	candidates, err := s.reconcile.ListOfferedTargetCandidates(ctx, now.UTC(), s.upgradeOfferTTL, offeredReconcileLimit)
	if err != nil {
		return 0, err
	}
	converged := 0
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return converged, err
		}
		status := inventory.RolloutStatus(c.RolloutStatus)
		target := inventory.TargetTransition{
			TargetID: c.TargetID,
			From:     inventory.RolloutTargetOffered,
			To:       inventory.RolloutTargetSkipped,
		}
		if c.Delivered {
			// 已投递但没有回报：不能伪装成从未发送的 skipped，failed +
			// offer_expired 明确表达“offer 过期且未完成”。
			target.To = inventory.RolloutTargetFailed
			target.Stage = "offered"
			target.ErrorCode = "offer_expired"
			target.ErrorDetail = "升级 offer 已投递，但在有效期内没有收到 Agent 结果"
		}
		err := s.store.ApplyRolloutTransition(ctx, c.OrgID, inventory.RolloutTransition{
			RolloutID: c.RolloutID, From: status, To: status, PauseReason: c.PauseReason,
			Targets: []inventory.TargetTransition{target},
		})
		switch {
		case err == nil:
			converged++
		case errors.Is(err, inventory.ErrRolloutStateConflict):
			// 并发扫描已收敛或计划状态已变化；下一轮重新评估。
		default:
			return converged, err
		}
	}
	return converged, nil
}
