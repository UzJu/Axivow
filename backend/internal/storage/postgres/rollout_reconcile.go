package postgres

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// 编译期断言：*Store 实现 offered target 收敛所需端口。
var (
	_ rollout.ReconcileStore = (*Store)(nil)
	_ rollout.AbortStore     = (*Store)(nil)
)

// undeliverableActionStatusesSQL 是“命令从未离开控制面”的状态集合。除未下发
// 状态外还包含 expired/failed/unsupported/denied/cancelled：动作过期 Worker
// 可能先于本 Worker 把未下发 action 置为终态，若不包含这些状态，target 将
// 永远停留在 offered 并占用端点。
const undeliverableActionStatusesSQL = `('requested', 'pending_approval', 'approved', 'authorized',
  'expired', 'failed', 'unsupported', 'denied', 'cancelled')`

// ListOfferedTargetCandidates 返回需要收敛的 offered target：
//   - 关联 action 从未投递（delivered_at IS NULL，且仍处于未下发状态），
//     并且计划已终态或 offered_at + offerTTL < now → skipped；
//   - 关联 action 已投递但实际投递时间（`delivered_at`，回退 `offered_at`）
//     加 offerTTL 已过，且 Agent 没有回报任何结果 → failed(offer_expired)。
//     过期口径必须用投递时间：计划暂停很久后才投递的 offer 若按物化时间
//     `offered_at` 计算，会在投递后立即被判过期，甚至误伤进行中的升级。
//
// 查询跨组织，按 offered_at 稳定排序并限制单轮数量。
func (s *Store) ListOfferedTargetCandidates(ctx context.Context, now time.Time, offerTTL time.Duration, limit int) ([]rollout.ReconcileCandidate, error) {
	if offerTTL <= 0 {
		offerTTL = rollout.DefaultUpgradeOfferTTL
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	cutoff := now.UTC().Add(-offerTTL)
	rows, err := s.pool.Query(ctx, `
SELECT r.organization_id::text, r.id::text, t.id::text, r.status, r.pause_reason,
       (a.delivered_at IS NOT NULL) AS delivered
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
JOIN control_actions a
  ON a.organization_id = r.organization_id
 AND a.id::text = t.action_id
WHERE t.status = 'offered'
  AND t.action_id <> ''
  AND t.offered_at IS NOT NULL
  AND (
    (
      a.delivered_at IS NULL
      AND a.status IN `+undeliverableActionStatusesSQL+`
      AND (r.status NOT IN ('active', 'paused') OR t.offered_at < $1)
    )
    OR (a.delivered_at IS NOT NULL AND COALESCE(a.delivered_at, t.offered_at) < $1)
  )
ORDER BY t.offered_at ASC NULLS FIRST, t.id ASC
LIMIT $2`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rollout.ReconcileCandidate{}
	for rows.Next() {
		var c rollout.ReconcileCandidate
		if err := rows.Scan(&c.OrgID, &c.RolloutID, &c.TargetID, &c.RolloutStatus, &c.PauseReason, &c.Delivered); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SkipOfferedTargets 把计划中所有仍在 offered 的 target 以 From=offered 条件
// 更新为 skipped，并写入 error_code=rollout_aborted 与中止原因。无论 action
// 是否已投递都释放占用；已进入 acknowledged/downloading/applying 的 target
// 不受影响。返回实际更新数，重复调用幂等。
func (s *Store) SkipOfferedTargets(ctx context.Context, orgID, rolloutID, reason string) (int, error) {
	if !isUUIDText(rolloutID) {
		return 0, inventory.ErrNotFound
	}
	var skipped int
	err := s.pool.QueryRow(ctx, `
WITH updated AS (
  UPDATE agent_rollout_targets t
  SET status = 'skipped', error_code = 'rollout_aborted', error_detail = $3, updated_at = now()
  FROM agent_rollouts r
  WHERE t.rollout_id = r.id
    AND r.organization_id = $1
    AND r.id = $2::uuid
    AND t.status = 'offered'
  RETURNING t.id
)
SELECT count(*) FROM updated`, orgID, rolloutID, reason).Scan(&skipped)
	return skipped, err
}
