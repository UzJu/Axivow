package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const rolloutColumns = `id, organization_id, target_version, rollback_version, status,
  scope, failure_threshold, auto_advance, window_start, window_end, pause_reason,
  COALESCE(created_by::text, ''), created_at, started_at, completed_at,
  rollback, COALESCE(parent_rollout_id::text, '')`

// 与 agent_rollouts 联查时必须带表别名限定列，否则 id/status/时间列会歧义。
const rolloutWaveColumns = `w.id, w.rollout_id, w.seq, w.percent, w.status, w.started_at, w.completed_at`

const rolloutTargetColumns = `t.id, t.rollout_id, t.wave_id, t.endpoint_id, t.os, t.arch, t.from_version,
  t.status, t.stage, t.error_code, t.error_detail, t.action_id, t.offered_at, t.restarted_at, t.verified_at, t.updated_at`

func scanRollout(row rowScanner) (inventory.AgentRollout, error) {
	var r inventory.AgentRollout
	var status string
	var scope []byte
	if err := row.Scan(&r.ID, &r.OrganizationID, &r.TargetVersion, &r.RollbackVersion, &status,
		&scope, &r.FailureThreshold, &r.AutoAdvance, &r.WindowStart, &r.WindowEnd, &r.PauseReason,
		&r.CreatedBy, &r.CreatedAt, &r.StartedAt, &r.CompletedAt, &r.Rollback, &r.ParentRolloutID); err != nil {
		return inventory.AgentRollout{}, err
	}
	r.Status = inventory.RolloutStatus(status)
	if len(scope) > 0 {
		if err := json.Unmarshal(scope, &r.Scope); err != nil {
			return inventory.AgentRollout{}, err
		}
	}
	return r, nil
}

func scanRolloutWave(row rowScanner) (inventory.RolloutWave, error) {
	var w inventory.RolloutWave
	var status string
	if err := row.Scan(&w.ID, &w.RolloutID, &w.Seq, &w.Percent, &status, &w.StartedAt, &w.CompletedAt); err != nil {
		return inventory.RolloutWave{}, err
	}
	w.Status = inventory.WaveStatus(status)
	return w, nil
}

func scanRolloutTarget(row rowScanner) (inventory.RolloutTarget, error) {
	var t inventory.RolloutTarget
	var status string
	if err := row.Scan(&t.ID, &t.RolloutID, &t.WaveID, &t.EndpointID, &t.OS, &t.Arch, &t.FromVersion,
		&status, &t.Stage, &t.ErrorCode, &t.ErrorDetail, &t.ActionID,
		&t.OfferedAt, &t.RestartedAt, &t.VerifiedAt, &t.UpdatedAt); err != nil {
		return inventory.RolloutTarget{}, err
	}
	t.Status = inventory.RolloutTargetStatus(status)
	return t, nil
}

func isRolloutConflict(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	switch pgErr.ConstraintName {
	case "agent_rollout_targets_endpoint_active_uniq", "agent_rollout_targets_rollout_id_endpoint_id_key":
		return true
	}
	return false
}

func (s *Store) CreateRollout(ctx context.Context, orgID string, r inventory.AgentRollout, waves []inventory.RolloutWave, targets []inventory.RolloutTargetDraft) (inventory.AgentRollout, error) {
	scope, err := json.Marshal(r.Scope)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var rolloutID string
	if err := tx.QueryRow(ctx, `
INSERT INTO agent_rollouts
  (organization_id, target_version, rollback_version, status, scope, failure_threshold,
   auto_advance, window_start, window_end, pause_reason, created_by, rollback, parent_rollout_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NULLIF($11, '')::uuid, $12, NULLIF($13, '')::uuid)
RETURNING id`,
		orgID, r.TargetVersion, r.RollbackVersion, string(r.Status), scope,
		r.FailureThreshold, r.AutoAdvance, r.WindowStart, r.WindowEnd, r.PauseReason, r.CreatedBy,
		r.Rollback, r.ParentRolloutID,
	).Scan(&rolloutID); err != nil {
		return inventory.AgentRollout{}, err
	}

	waveIDs := make(map[int]string, len(waves))
	for _, w := range waves {
		var waveID string
		if err := tx.QueryRow(ctx, `
INSERT INTO agent_rollout_waves (rollout_id, seq, percent, status)
VALUES ($1, $2, $3, $4) RETURNING id`,
			rolloutID, w.Seq, w.Percent, string(w.Status)).Scan(&waveID); err != nil {
			return inventory.AgentRollout{}, err
		}
		waveIDs[w.Seq] = waveID
	}
	for _, t := range targets {
		waveID, ok := waveIDs[t.WaveSeq]
		if !ok {
			return inventory.AgentRollout{}, fmt.Errorf("target 引用了不存在的波次 %d", t.WaveSeq)
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agent_rollout_targets
  (rollout_id, wave_id, endpoint_id, os, arch, from_version, status)
VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			rolloutID, waveID, t.EndpointID, t.OS, t.Arch, t.FromVersion,
			string(inventory.RolloutTargetPending)); err != nil {
			if isRolloutConflict(err) {
				return inventory.AgentRollout{}, inventory.ErrRolloutConflict
			}
			return inventory.AgentRollout{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return inventory.AgentRollout{}, err
	}
	return s.GetRollout(ctx, orgID, rolloutID)
}

func (s *Store) GetRollout(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error) {
	if !isUUIDText(rolloutID) {
		return inventory.AgentRollout{}, inventory.ErrNotFound
	}
	r, err := scanRollout(s.pool.QueryRow(ctx,
		`SELECT `+rolloutColumns+` FROM agent_rollouts WHERE organization_id = $1 AND id = $2::uuid`,
		orgID, rolloutID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.AgentRollout{}, inventory.ErrNotFound
	}
	return r, err
}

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

func (s *Store) ListRollouts(ctx context.Context, orgID string, filter inventory.RolloutFilter) ([]inventory.AgentRollout, string, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + rolloutColumns + ` FROM agent_rollouts WHERE organization_id = $1`
	args := []any{orgID}
	if filter.Status != "" {
		args = append(args, filter.Status)
		q += fmt.Sprintf(` AND status = $%d`, len(args))
	}
	if filter.Cursor != "" {
		if !isUUIDText(filter.Cursor) {
			return nil, "", inventory.ErrInvalidCursor
		}
		exists, err := s.rolloutCursorAnchorExists(ctx, orgID, filter.Cursor)
		if err != nil {
			return nil, "", err
		}
		if !exists {
			return nil, "", inventory.ErrInvalidCursor
		}
		args = append(args, filter.Cursor)
		q += fmt.Sprintf(` AND (created_at, id) < (
			SELECT created_at, id FROM agent_rollouts WHERE organization_id = $1 AND id = $%d::uuid)`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []inventory.AgentRollout{}
	for rows.Next() {
		r, err := scanRollout(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

func (s *Store) ListRolloutWaves(ctx context.Context, orgID, rolloutID string) ([]inventory.RolloutWave, error) {
	if !isUUIDText(rolloutID) {
		return nil, inventory.ErrNotFound
	}
	rows, err := s.pool.Query(ctx, `
SELECT `+rolloutWaveColumns+`
FROM agent_rollout_waves w
JOIN agent_rollouts r ON r.id = w.rollout_id
WHERE r.organization_id = $1 AND r.id = $2::uuid
ORDER BY w.seq ASC`, orgID, rolloutID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []inventory.RolloutWave{}
	for rows.Next() {
		w, err := scanRolloutWave(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) ListRolloutTargets(ctx context.Context, orgID, rolloutID string, filter inventory.RolloutTargetFilter) ([]inventory.RolloutTarget, string, error) {
	if !isUUIDText(rolloutID) {
		return nil, "", inventory.ErrNotFound
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + rolloutTargetColumns + `
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
WHERE r.organization_id = $1 AND r.id = $2::uuid`
	args := []any{orgID, rolloutID}
	if filter.Status != "" {
		args = append(args, filter.Status)
		q += fmt.Sprintf(` AND t.status = $%d`, len(args))
	}
	if filter.OS != "" {
		args = append(args, filter.OS)
		q += fmt.Sprintf(` AND t.os = $%d`, len(args))
	}
	if filter.WaveID != "" {
		args = append(args, filter.WaveID)
		q += fmt.Sprintf(` AND t.wave_id::text = $%d`, len(args))
	}
	if filter.Cursor != "" {
		if !isUUIDText(filter.Cursor) {
			return nil, "", inventory.ErrInvalidCursor
		}
		var exists bool
		if err := s.pool.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM agent_rollout_targets t
  JOIN agent_rollouts r ON r.id = t.rollout_id
  WHERE r.organization_id = $1 AND r.id = $2::uuid AND t.id = $3::uuid)`,
			orgID, rolloutID, filter.Cursor).Scan(&exists); err != nil {
			return nil, "", err
		}
		if !exists {
			return nil, "", inventory.ErrInvalidCursor
		}
		args = append(args, filter.Cursor)
		q += fmt.Sprintf(` AND t.id > $%d::uuid`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY t.id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []inventory.RolloutTarget{}
	for rows.Next() {
		target, err := scanRolloutTarget(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, target)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

func (s *Store) GetRolloutTarget(ctx context.Context, orgID, rolloutID, endpointID string) (inventory.RolloutTarget, error) {
	if !isUUIDText(rolloutID) || !isUUIDText(endpointID) {
		return inventory.RolloutTarget{}, inventory.ErrNotFound
	}
	t, err := scanRolloutTarget(s.pool.QueryRow(ctx, `
SELECT `+rolloutTargetColumns+`
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
WHERE r.organization_id = $1 AND r.id = $2::uuid AND t.endpoint_id = $3::uuid`,
		orgID, rolloutID, endpointID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.RolloutTarget{}, inventory.ErrNotFound
	}
	return t, err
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

// ApplyRolloutTransition 在一个事务内对 rollout/wave/target 做条件状态迁移。
// 任一行 From 与当前状态不符时返回 inventory.ErrRolloutStateConflict，
// 事务整体回滚；不允许无条件 UPDATE。
func (s *Store) ApplyRolloutTransition(ctx context.Context, orgID string, tr inventory.RolloutTransition) error {
	if !isUUIDText(tr.RolloutID) {
		return inventory.ErrRolloutStateConflict
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
UPDATE agent_rollouts
SET status = $2,
    pause_reason = $3,
    started_at = COALESCE($4, started_at),
    completed_at = COALESCE($5, completed_at)
WHERE organization_id = $1 AND id = $6::uuid AND status = $7`,
		orgID, string(tr.To), tr.PauseReason, tr.StartedAt, tr.CompletedAt, tr.RolloutID, string(tr.From))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return inventory.ErrRolloutStateConflict
	}

	for _, w := range tr.Waves {
		if !isUUIDText(w.WaveID) {
			return inventory.ErrRolloutStateConflict
		}
		tag, err := tx.Exec(ctx, `
UPDATE agent_rollout_waves w
SET status = $1,
    started_at = COALESCE($2, w.started_at),
    completed_at = COALESCE($3, w.completed_at)
FROM agent_rollouts r
WHERE w.rollout_id = r.id AND r.organization_id = $4 AND r.id = $5::uuid
  AND w.id = $6::uuid AND w.status = $7`,
			string(w.To), w.StartedAt, w.CompletedAt, orgID, tr.RolloutID, w.WaveID, string(w.From))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return inventory.ErrRolloutStateConflict
		}
	}

	for _, t := range tr.Targets {
		if !isUUIDText(t.TargetID) {
			return inventory.ErrRolloutStateConflict
		}
		tag, err := tx.Exec(ctx, `
UPDATE agent_rollout_targets t
SET status = $1, stage = $2, error_code = $3, error_detail = $4,
    restarted_at = COALESCE($5, t.restarted_at),
    verified_at = COALESCE($6, t.verified_at),
    updated_at = now()
FROM agent_rollouts r
WHERE t.rollout_id = r.id AND r.organization_id = $7 AND r.id = $8::uuid
  AND t.id = $9::uuid AND t.status = $10`,
			string(t.To), t.Stage, t.ErrorCode, t.ErrorDetail, t.RestartedAt, t.VerifiedAt,
			orgID, tr.RolloutID, t.TargetID, string(t.From))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return inventory.ErrRolloutStateConflict
		}
	}
	return tx.Commit(ctx)
}

// ListGroupEndpoints 返回设备组内可升级端点的创建时快照，按 hostname 稳定
// 排序，排除 revoked/uninstalled。组成员关系只在创建计划时读取一次。
func (s *Store) ListGroupEndpoints(ctx context.Context, orgID string, groupIDs []string) ([]inventory.Endpoint, error) {
	if len(groupIDs) == 0 {
		return []inventory.Endpoint{}, nil
	}
	rows, err := s.pool.Query(ctx, endpointSelect+`
WHERE e.organization_id = $1
  AND e.group_id::text = ANY($2::text[])
  AND e.status NOT IN ('revoked', 'uninstalled')
ORDER BY e.hostname ASC, e.id ASC`, orgID, groupIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []inventory.Endpoint{}
	for rows.Next() {
		ep, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ep)
	}
	return out, rows.Err()
}

// ActionIDByIdempotencyKey 回查幂等键对应的 control action id（组织内）。
// 用于崩溃窗口恢复：action 已创建但 target.action_id 尚未回写。
func (s *Store) ActionIDByIdempotencyKey(ctx context.Context, orgID, key string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
SELECT id FROM control_actions WHERE organization_id = $1 AND idempotency_key = $2`,
		orgID, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", inventory.ErrNotFound
	}
	return id, err
}

// MarkTargetOffered 把 pending target 条件推进为 offered 并回写 action_id；
// 返回 false 表示 target 已被并发物化或不再 pending（幂等，不报错）。
func (s *Store) MarkTargetOffered(ctx context.Context, orgID, targetID, actionID string) (bool, error) {
	if !isUUIDText(targetID) {
		return false, nil
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE agent_rollout_targets t
SET action_id = $1, status = 'offered', offered_at = now(), updated_at = now()
FROM agent_rollouts r
WHERE t.rollout_id = r.id AND r.organization_id = $2
  AND t.id = $3::uuid AND t.status = 'pending' AND t.action_id = ''`,
		actionID, orgID, targetID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ActiveRolloutEndpointIDs 返回本组织所有非终态 target 的 endpoint -> rollout
// 映射，用于创建前预检 conflicting_rollout。
func (s *Store) ActiveRolloutEndpointIDs(ctx context.Context, orgID string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `
SELECT t.endpoint_id::text, t.rollout_id::text
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
WHERE r.organization_id = $1
  AND t.status NOT IN ('verified', 'failed', 'rolled_back', 'skipped')`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var endpointID, rolloutID string
		if err := rows.Scan(&endpointID, &rolloutID); err != nil {
			return nil, err
		}
		out[endpointID] = rolloutID
	}
	return out, rows.Err()
}
