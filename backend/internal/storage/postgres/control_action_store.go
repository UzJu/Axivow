package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func scanAction(row rowScanner) (runtime.Action, error) {
	var a runtime.Action
	var params, evidence []byte
	err := row.Scan(&a.ID, &a.OrganizationID, &a.Type, &a.TargetType, &a.TargetID, &a.Status,
		&a.Reason, &a.IdempotencyKey, &params, &a.CreatedAt, &a.CompletedAt,
		&a.IntentHash, &a.ExpiresAt, &a.RequiredCapability, &a.DeliveredAt,
		&evidence, &a.ParentBatchID,
		&a.StateVersion, &a.CreatedByActorType, &a.CreatedByActorID, &a.UpdatedAt)
	if err != nil {
		return a, err
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &a.Parameters); err != nil {
			return a, err
		}
	}
	if len(evidence) > 0 {
		if err := json.Unmarshal(evidence, &a.ResultEvidence); err != nil {
			return a, err
		}
		if len(a.ResultEvidence) == 0 {
			a.ResultEvidence = nil
		}
	}
	return a, nil
}

// CreateAction 在单个事务内写入动作与对应的审计链事件：INSERT 成功后追加
// action.<type> 审计 Entry，任一审计写入失败都会回滚动作创建（fail-closed）。
// 审计 source/actor 由 CreatedByActorType/ID 决定，缺省按 system 记录。
func (s *Store) CreateAction(ctx context.Context, orgID string, a runtime.Action) (runtime.Action, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return runtime.Action{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var id string
	err = tx.QueryRow(ctx, `
INSERT INTO control_actions
  (organization_id, type, target_type, target_id, status, reason, idempotency_key, parameters,
   intent_hash, expires_at, required_capability,
   created_by_actor_type, created_by_actor_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING id`, orgID, a.Type, a.TargetType, a.TargetID, string(runtime.CanonicalActionStatus(a.Status)),
		a.Reason, a.IdempotencyKey, actionParameters(a.Parameters), a.IntentHash, a.ExpiresAt,
		a.RequiredCapability, a.CreatedByActorType, a.CreatedByActorID).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return runtime.Action{}, fmt.Errorf("重复的幂等键: %s", a.IdempotencyKey)
		}
		return runtime.Action{}, err
	}
	if err := s.appendActionCreateAuditTx(ctx, tx, orgID, actionCreateAudit{
		ActionType:         a.Type,
		TargetType:         a.TargetType,
		TargetID:           a.TargetID,
		ActionID:           id,
		Status:             string(runtime.CanonicalActionStatus(a.Status)),
		Reason:             a.Reason,
		RequiredCapability: a.RequiredCapability,
		IntentHash:         a.IntentHash,
		ActorType:          a.CreatedByActorType,
		ActorID:            a.CreatedByActorID,
	}); err != nil {
		return runtime.Action{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return runtime.Action{}, err
	}
	return s.GetAction(ctx, orgID, id)
}

func (s *Store) GetAction(ctx context.Context, orgID, actionID string) (runtime.Action, error) {
	// id 列是 uuid；伪造/损坏的 pending 标记会带来任意字符串，直接传给
	// PostgreSQL 会触发 22P02 并断开控制流。非法 ID 一律按不存在处理。
	if !isUUIDText(actionID) {
		return runtime.Action{}, runtime.ErrNotFound
	}
	a, err := scanAction(s.pool.QueryRow(ctx, `
SELECT `+actionColumns+`
FROM control_actions WHERE organization_id = $1 AND id = $2`, orgID, actionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return a, err
}

// ActionByIdempotencyKey returns the action stored under an idempotency key in
// the organization. Idempotency keys are globally unique, so the organization
// scope only prevents returning another tenant's row.
func (s *Store) ActionByIdempotencyKey(ctx context.Context, orgID, key string) (runtime.Action, error) {
	if key == "" {
		return runtime.Action{}, runtime.ErrNotFound
	}
	a, err := scanAction(s.pool.QueryRow(ctx, `
SELECT `+actionColumns+`
FROM control_actions WHERE organization_id = $1 AND idempotency_key = $2`, orgID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return a, err
}

// ListActions 按 id 升序返回一页动作，全部过滤条件在 SQL 中参数化应用，
// 因此筛选后仍按 limit 分页；cursor 是上一页最后一条的 id（keyset）。
func (s *Store) ListActions(ctx context.Context, orgID string, filter runtime.ActionListFilter) ([]runtime.Action, string, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT ` + actionColumns + `
FROM control_actions WHERE organization_id = $1`
	args := []any{orgID}
	if len(filter.Statuses) > 0 {
		statuses := make([]string, 0, len(filter.Statuses))
		for _, status := range filter.Statuses {
			statuses = append(statuses, string(runtime.CanonicalActionStatus(status)))
		}
		args = append(args, statuses)
		q += fmt.Sprintf(` AND status = ANY($%d)`, len(args))
	}
	if filter.Type != "" {
		args = append(args, filter.Type)
		q += fmt.Sprintf(` AND type = $%d`, len(args))
	}
	if filter.TargetType != "" {
		args = append(args, filter.TargetType)
		q += fmt.Sprintf(` AND target_type = $%d`, len(args))
	}
	if filter.TargetID != "" {
		args = append(args, filter.TargetID)
		q += fmt.Sprintf(` AND target_id = $%d`, len(args))
	}
	if filter.CommandID != "" {
		// command_id 在当前模型中就是 action id（delivery 用 action.ID 作为
		// ControlCommand.command_id）。id 列是 uuid，非法 ID 不可能匹配任何
		// 行，直接返回空页，避免把 22P02 变成 500。
		if !isUUIDText(filter.CommandID) {
			return nil, "", nil
		}
		args = append(args, filter.CommandID)
		q += fmt.Sprintf(` AND id = $%d`, len(args))
	}
	if filter.Cursor != "" {
		args = append(args, filter.Cursor)
		q += fmt.Sprintf(` AND id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []runtime.Action
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, a)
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

// UpdateActionStatus keeps the legacy per-report API but routes it through the
// state machine: the current status is loaded first and the transition is
// applied transactionally. It never performs an unconditional UPDATE.
//
// The read outside the transition's row lock can go stale: the delivery loop
// may mark the same action dispatched between the read and the CAS. A stale
// expectation is retried with a fresh read instead of surfacing a conflict to
// the Agent stream; a transition the state machine really rejects still fails.
func (s *Store) UpdateActionStatus(ctx context.Context, orgID, actionID string, status runtime.ActionStatus, reason string) (runtime.Action, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		current, err := s.GetAction(ctx, orgID, actionID)
		if err != nil {
			return runtime.Action{}, err
		}
		updated, err := s.TransitionAction(ctx, orgID, actionID, current.Status, status, "system", "", reason, nil)
		if err == nil {
			return updated, nil
		}
		if !errors.Is(err, runtime.ErrActionStateConflict) {
			return runtime.Action{}, err
		}
		lastErr = err
	}
	return runtime.Action{}, lastErr
}

// RecordActionEvidence merges Agent-reported progress evidence into
// result_evidence without changing the action status. It lets the console show
// in-flight stages (for example an upgrade that is downloading or applying)
// before the terminal outcome arrives. The merge keeps earlier keys so a later
// report does not erase delivered_at-style evidence written by other paths.
func (s *Store) RecordActionEvidence(ctx context.Context, orgID, actionID string, evidence map[string]any) (runtime.Action, error) {
	data, err := actionEvidenceJSON(evidence)
	if err != nil {
		return runtime.Action{}, err
	}
	if data == nil {
		return s.GetAction(ctx, orgID, actionID)
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE control_actions
SET result_evidence = COALESCE(result_evidence, '{}'::jsonb) || $3::jsonb,
    updated_at = now()
WHERE organization_id = $1 AND id = $2`, orgID, actionID, string(data))
	if err != nil {
		return runtime.Action{}, err
	}
	if tag.RowsAffected() == 0 {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return s.GetAction(ctx, orgID, actionID)
}

func (s *Store) PendingActionsForEndpoint(ctx context.Context, orgID, endpointID string) ([]runtime.Action, error) {
	// Only dispatchable states are delivered.
	//
	// The action target is resolved against this endpoint without trusting the
	// row's own claim: endpoint targets match the endpoint id, session targets
	// must resolve to a session owned by this endpoint, and agent targets must
	// resolve to an installation of this endpoint (either the target id itself or
	// the installation resolved at creation time). Every branch is
	// organization-scoped so another organization's session/agent target can
	// never be delivered here.
	rows, err := s.pool.Query(ctx, `
SELECT `+actionColumns+`
FROM control_actions a
WHERE a.organization_id = $1
  AND a.status IN ('requested', 'authorized', 'approved')
  AND (
    (a.target_type = 'endpoint' AND a.target_id = $2)
    OR (a.target_type = 'session' AND EXISTS (
        SELECT 1 FROM agent_sessions s
        WHERE s.organization_id = $1
          AND s.id::text = a.target_id
          AND s.endpoint_id::text = $2))
    OR (a.target_type = 'agent' AND EXISTS (
        SELECT 1 FROM agent_installations i
        WHERE i.organization_id = $1
          AND i.endpoint_id::text = $2
          AND (
            i.installation_id = a.target_id
            OR (
              COALESCE(a.parameters->>'agent_installation_id', '') <> ''
              AND i.installation_id = a.parameters->>'agent_installation_id'
            )
          )))
  )
ORDER BY a.created_at ASC`, orgID, endpointID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.Action
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
