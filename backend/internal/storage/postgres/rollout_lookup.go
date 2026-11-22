package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// rolloutCursorAnchorExists 确认 keyset 游标指向的行仍然存在。游标行被删除时
// 继续用 (created_at,id) 子查询会静默返回空页，看起来像“没有更多数据”；
// 这里改为明确的 ErrInvalidCursor。
func (s *Store) rolloutCursorAnchorExists(ctx context.Context, orgID, cursor string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM agent_rollouts WHERE organization_id = $1 AND id = $2::uuid)`,
		orgID, cursor).Scan(&exists)
	return exists, err
}

// GetRestartedTargetByEndpoint 走 agent_rollout_targets_endpoint_idx，并依赖
// 部分唯一索引保证一个端点至多一个非终态 target。心跳确认只需要这一条记录，
// 不再扫描组织内全部非终态 target。
func (s *Store) GetRestartedTargetByEndpoint(ctx context.Context, orgID, endpointID string) (inventory.RolloutTarget, bool, error) {
	if !isUUIDText(endpointID) {
		return inventory.RolloutTarget{}, false, nil
	}
	t, err := scanRolloutTarget(s.pool.QueryRow(ctx, `
SELECT `+rolloutTargetColumns+`
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
WHERE r.organization_id = $1 AND t.endpoint_id = $2::uuid AND t.status = 'restarted'
LIMIT 1`, orgID, endpointID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.RolloutTarget{}, false, nil
	}
	if err != nil {
		return inventory.RolloutTarget{}, false, err
	}
	return t, true, nil
}
