package postgres

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// 编译期断言：*Store 实现自动推进 Worker 所需的候选查询与计数端口。
var _ rollout.AutoAdvanceStore = (*Store)(nil)

// autoAdvanceCandidateLimit bounds one candidate scan; the service asks for 200.
const autoAdvanceCandidateLimit = 200

// ListAutoAdvanceRollouts 返回窗口已开始的 active 自动计划，包含尚未 start
// 的计划（由 Service.AutoAdvance 自动激活第一波）。窗口未开始的不进入候选；
// 窗口已过期的进入候选，由 Service.AutoAdvance 调用 Pause(window_elapsed)。
// 查询本身不加锁：并发 Worker 可以拿到同一计划，由 ApplyRolloutTransition
// 的状态 CAS 决定唯一生效方。
func (s *Store) ListAutoAdvanceRollouts(ctx context.Context, now time.Time, limit int) ([]rollout.AutoAdvanceCandidate, error) {
	if limit <= 0 || limit > autoAdvanceCandidateLimit {
		limit = autoAdvanceCandidateLimit
	}
	rows, err := s.pool.Query(ctx, `
SELECT id::text, organization_id
FROM agent_rollouts
WHERE status = 'active'
  AND auto_advance = true
  AND (window_start IS NULL OR window_start <= $1)
ORDER BY created_at ASC
LIMIT $2`, now.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rollout.AutoAdvanceCandidate{}
	for rows.Next() {
		var c rollout.AutoAdvanceCandidate
		if err := rows.Scan(&c.RolloutID, &c.OrgID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListMaterializationCandidates 返回 active 且已 start、当前 active 波仍有
// status='pending' 且 action_id 为空的 target 的计划。覆盖手动计划，仅用于
// 幂等补物化；不参与自动推进。
func (s *Store) ListMaterializationCandidates(ctx context.Context, limit int) ([]rollout.AutoAdvanceCandidate, error) {
	if limit <= 0 || limit > autoAdvanceCandidateLimit {
		limit = autoAdvanceCandidateLimit
	}
	rows, err := s.pool.Query(ctx, `
SELECT DISTINCT r.id::text, r.organization_id::text, r.created_at
FROM agent_rollouts r
JOIN agent_rollout_waves w ON w.rollout_id = r.id AND w.status = 'active'
JOIN agent_rollout_targets t ON t.wave_id = w.id
WHERE r.status = 'active'
  AND r.started_at IS NOT NULL
  AND t.status = 'pending'
  AND t.action_id = ''
ORDER BY r.created_at ASC
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rollout.AutoAdvanceCandidate{}
	for rows.Next() {
		var c rollout.AutoAdvanceCandidate
		var createdAt time.Time
		if err := rows.Scan(&c.RolloutID, &c.OrgID, &createdAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// RolloutTargetCounts 返回计划级 failed 与已结束 target 数。失败率分母只含
// failed/verified/rolled_back/skipped；restarted 仍是等待心跳确认的中间态，
// 不计入分母。组织条件同时约束子查询，跨组织调用不会读到其他组织的数据。
func (s *Store) RolloutTargetCounts(ctx context.Context, orgID, rolloutID string) (int, int, error) {
	if !isUUIDText(rolloutID) {
		return 0, 0, nil
	}
	var failed, finished int
	err := s.pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE t.status = 'failed') AS failed,
       count(*) FILTER (WHERE t.status IN ('failed', 'verified', 'rolled_back', 'skipped')) AS finished
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
WHERE r.organization_id = $1 AND r.id = $2::uuid`, orgID, rolloutID).Scan(&failed, &finished)
	if err != nil {
		return 0, 0, err
	}
	return failed, finished, nil
}
