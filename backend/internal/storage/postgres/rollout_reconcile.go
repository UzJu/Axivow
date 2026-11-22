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

// ListOfferedTargetCandidates 返回需要收敛的 offered target：关联 action 从未
// 投递（delivered_at IS NULL），且计划已终态或 offered_at + offerTTL < now。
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
SELECT r.organization_id::text, r.id::text, t.id::text, r.status, r.pause_reason
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
JOIN control_actions a
  ON a.organization_id = r.organization_id
 AND a.id::text = t.action_id
WHERE t.status = 'offered'
  AND t.action_id <> ''
  AND a.delivered_at IS NULL
  AND a.status IN `+undeliverableActionStatusesSQL+`
  AND (
    r.status NOT IN ('active', 'paused')
    OR (t.offered_at IS NOT NULL AND t.offered_at < $1)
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
		if err := rows.Scan(&c.OrgID, &c.RolloutID, &c.TargetID, &c.RolloutStatus, &c.PauseReason); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SkipUndeliveredOfferedTargets 把计划中 offered 且关联 action 从未投递的
// target 以 From=offered 条件更新为 skipped。已投递或执行中的 target 不受
// 影响；返回实际更新数，重复调用幂等。
func (s *Store) SkipUndeliveredOfferedTargets(ctx context.Context, orgID, rolloutID string) (int, error) {
	if !isUUIDText(rolloutID) {
		return 0, inventory.ErrNotFound
	}
	var skipped int
	err := s.pool.QueryRow(ctx, `
WITH updated AS (
  UPDATE agent_rollout_targets t
  SET status = 'skipped', updated_at = now()
  FROM agent_rollouts r, control_actions a
  WHERE t.rollout_id = r.id
    AND a.organization_id = r.organization_id
    AND a.id::text = t.action_id
    AND r.organization_id = $1
    AND r.id = $2::uuid
    AND t.status = 'offered'
    AND a.delivered_at IS NULL
    AND a.status IN `+undeliverableActionStatusesSQL+`
  RETURNING t.id
)
SELECT count(*) FROM updated`, orgID, rolloutID).Scan(&skipped)
	return skipped, err
}
