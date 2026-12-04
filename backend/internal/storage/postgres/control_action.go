package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// actionColumns is the canonical SELECT list for control_actions. Every action
// query uses it so scanAction always receives the same column order.
const actionColumns = `id, organization_id, type, target_type, target_id, status, reason, idempotency_key,
       parameters, created_at, completed_at,
       intent_hash, expires_at, COALESCE(approval_request_id::text, ''),
       COALESCE(approval_grant_id::text, ''), required_capability,
       delivered_at, result_evidence, COALESCE(parent_batch_id::text, ''),
       state_version, created_by_actor_type, created_by_actor_id, updated_at`

// actionOutcomeCompleted reports whether the status is a completed outcome, so
// completed_at is stamped once the action reaches it.
func actionOutcomeCompleted(status runtime.ActionStatus) bool {
	switch runtime.CanonicalActionStatus(status) {
	case runtime.ActionSucceeded, runtime.ActionPartial, runtime.ActionFailed,
		runtime.ActionUnsupported, runtime.ActionExpired, runtime.ActionRecovered,
		runtime.ActionRolledBack, runtime.ActionDenied, runtime.ActionCancelled,
		runtime.ActionVerified:
		return true
	default:
		return false
	}
}

func actionEvidenceJSON(evidence map[string]any) ([]byte, error) {
	if evidence == nil {
		return nil, nil
	}
	data, err := json.Marshal(evidence)
	if err != nil {
		return nil, fmt.Errorf("序列化动作证据: %w", err)
	}
	return data, nil
}

// TransitionAction applies one whitelisted status transition inside a single
// transaction. The action row is locked (FOR UPDATE), the caller's expected
// "from" state must match the persisted state, and the transition must be
// allowed by runtime.ValidateTransition. Each applied transition appends one
// control_action_events row with a per-action contiguous seq.
func (s *Store) TransitionAction(ctx context.Context, orgID, actionID string, from, to runtime.ActionStatus, actorType, actorID, reason string, evidence map[string]any) (runtime.Action, error) {
	evidenceJSON, err := actionEvidenceJSON(evidence)
	if err != nil {
		return runtime.Action{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return runtime.Action{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var currentStatus string
	var actionType string
	var stateVersion int64
	var targetType, targetID, approvalGrantID, uninstallInstallation string
	err = tx.QueryRow(ctx, `
SELECT status, type, state_version, target_type, target_id, COALESCE(approval_grant_id::text, ''), COALESCE(uninstall_installation_id, '')
FROM control_actions
WHERE organization_id = $1 AND id = $2
FOR UPDATE`, orgID, actionID).Scan(&currentStatus, &actionType, &stateVersion,
		&targetType, &targetID, &approvalGrantID, &uninstallInstallation)
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.Action{}, runtime.ErrNotFound
	}
	if err != nil {
		return runtime.Action{}, err
	}
	current := runtime.ActionStatus(currentStatus)
	if !runtime.ActionStatusEquivalent(from, current) {
		return runtime.Action{}, fmt.Errorf("%w: 当前状态 %s，期望 %s", runtime.ErrActionStateConflict, current, from)
	}
	canonicalTo := runtime.CanonicalActionStatus(to)
	if actionType == "uninstall" && canonicalTo == runtime.ActionVerified {
		if actorType != runtime.UninstallVerifierActor || actorID == "" || current == runtime.ActionVerified || targetType != "endpoint" {
			return runtime.Action{}, runtime.ErrInvalidActionTransition
		}
		if err := verifyUninstallTx(ctx, tx, orgID, actionID, targetID, evidenceJSON); err != nil {
			return runtime.Action{}, err
		}
	}
	if actionType == "uninstall" && actorType == "agent" && uninstallInstallation != actorID {
		return runtime.Action{}, runtime.ErrActionStateConflict
	}
	// A repeated report of the current state is an idempotent no-op: no update
	// and no new event. The row lock is released before re-reading.
	if runtime.ActionStatusEquivalent(from, to) {
		_ = tx.Rollback(ctx)
		return s.GetAction(ctx, orgID, actionID)
	}
	if err := runtime.ValidateTransition(current, to); err != nil {
		// Upgrades report their final outcome directly; only they are allowed to
		// skip the acknowledged/executing sequence.
		if !runtime.CanTransitionAction(actionType, current, to) {
			return runtime.Action{}, err
		}
	}
	completed := actionOutcomeCompleted(canonicalTo)
	// nil keeps the existing result_evidence; a supplied map replaces it.
	var evidenceParam any
	if evidenceJSON != nil {
		evidenceParam = string(evidenceJSON)
	}
	_, err = tx.Exec(ctx, `
UPDATE control_actions
SET status = $1,
    reason = $2,
    state_version = state_version + 1,
    updated_at = now(),
    completed_at = CASE WHEN $3 THEN now() ELSE completed_at END,
    delivered_at = CASE WHEN $1 = 'dispatched' THEN COALESCE(delivered_at, now()) ELSE delivered_at END,
    result_evidence = CASE WHEN $4::jsonb IS NULL THEN result_evidence ELSE $4::jsonb END
WHERE organization_id = $5 AND id = $6`,
		string(canonicalTo), reason, completed, evidenceParam, orgID, actionID)
	if err != nil {
		return runtime.Action{}, err
	}

	var seq int64
	if err := tx.QueryRow(ctx, `
SELECT COALESCE(MAX(seq), 0) + 1 FROM control_action_events WHERE action_id = $1`, actionID).Scan(&seq); err != nil {
		return runtime.Action{}, err
	}
	payload := string(evidenceJSON)
	if payload == "" {
		payload = "{}"
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO control_action_events
  (organization_id, action_id, seq, event_type, from_status, to_status, actor_type, actor_id, reason, payload)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		orgID, actionID, seq, runtime.ActionEventStatusTransition, string(current), string(canonicalTo),
		actorType, actorID, reason, payload); err != nil {
		return runtime.Action{}, err
	}
	// 状态迁移与审计在同一事务：审计失败时状态更新和事件一起回滚。
	if err := s.appendActionTransitionAuditTx(ctx, tx, orgID, actionTransitionAudit{
		TargetType:   targetType,
		TargetID:     targetID,
		ActionID:     actionID,
		ApprovalID:   approvalGrantID,
		ActorType:    actorType,
		ActorID:      actorID,
		Reason:       reason,
		FromStatus:   string(current),
		ToStatus:     string(canonicalTo),
		StateVersion: stateVersion + 1,
		Evidence:     evidence,
	}); err != nil {
		return runtime.Action{}, err
	}
	if actionType == "uninstall" && targetType == "endpoint" && actorType == "agent" {
		// The action result and endpoint projection must either both commit or
		// both roll back, including token invalidation.
		if status, ok := evidence["endpoint_status"].(string); ok && status != "uninstalled" {
			_, err := tx.Exec(ctx, `UPDATE endpoints SET status = $1
WHERE organization_id = $2 AND id::text = $3 AND status NOT IN ('revoked', 'uninstalled')`, status, orgID, targetID)
			if err != nil {
				return runtime.Action{}, err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return runtime.Action{}, err
	}
	return s.GetAction(ctx, orgID, actionID)
}

// ListActionEvents returns the immutable timeline for one action in seq order.
// Cross-organization access returns an empty list, not another org's events.
func (s *Store) ListActionEvents(ctx context.Context, orgID, actionID string) ([]runtime.ActionEvent, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, organization_id, action_id, seq, event_type, from_status, to_status,
       actor_type, actor_id, reason, payload, created_at
FROM control_action_events
WHERE organization_id = $1 AND action_id = $2
ORDER BY seq ASC`, orgID, actionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.ActionEvent
	for rows.Next() {
		var event runtime.ActionEvent
		var payload []byte
		if err := rows.Scan(&event.ID, &event.OrganizationID, &event.ActionID, &event.Seq,
			&event.EventType, &event.FromStatus, &event.ToStatus, &event.ActorType,
			&event.ActorID, &event.Reason, &payload, &event.CreatedAt); err != nil {
			return nil, err
		}
		if len(payload) > 0 {
			if err := json.Unmarshal(payload, &event.Payload); err != nil {
				return nil, err
			}
		}
		if len(event.Payload) == 0 {
			event.Payload = nil
		}
		out = append(out, event)
	}
	return out, rows.Err()
}

// actionExpiryDueStatusesSQL 列出可被后台过期任务改写的前置状态：
// requested、pending_approval、approved 以及 approved 的旧别名 authorized。
// dispatched/acknowledged/executing 已由 Agent 租约接管，终态不可回退，二者
// 都不参与离线过期。
const actionExpiryDueStatusesSQL = `('requested', 'pending_approval', 'approved', 'authorized')`

// actionExpiryReason 是系统过期迁移写入事件流的固定原因。
const actionExpiryReason = "deadline_exceeded"

// defaultActionExpiryBatchSize 是单次 FOR UPDATE SKIP LOCKED 取行上限。
const defaultActionExpiryBatchSize = 100

// ExpireDueActions 在一个事务内把某组织已到截止时间且尚未下发的动作迁移为
// expired。每行按状态与 state_version 做 CAS，成功时 state_version+1、
// completed_at=now()，追加一条 control_action_events（system /
// status_transition / reason=deadline_exceeded）以及一条 action.expired
// 审计链事件（source=worker）。分批取行使用 FOR UPDATE SKIP LOCKED，与其他
// 写入者并发时不会重复处理；任何一步失败（含审计写入失败）都回滚整个事务
// 并返回错误。返回值是实际完成迁移的行数。
func (s *Store) ExpireDueActions(ctx context.Context, orgID string, now time.Time, limit int) (int64, error) {
	if limit <= 0 {
		limit = defaultActionExpiryBatchSize
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	type dueAction struct {
		id            string
		status        string
		stateVersion  int64
		targetType    string
		targetID      string
		approvalGrant string
	}
	var total int64
	for {
		rows, err := tx.Query(ctx, `
SELECT id, status, state_version, target_type, target_id, COALESCE(approval_grant_id::text, '')
FROM control_actions
WHERE organization_id = $1
  AND status IN `+actionExpiryDueStatusesSQL+`
  AND expires_at IS NOT NULL
  AND expires_at <= $2
ORDER BY expires_at ASC, id ASC
LIMIT $3
FOR UPDATE SKIP LOCKED`, orgID, now.UTC(), limit)
		if err != nil {
			return 0, err
		}
		batch := make([]dueAction, 0, limit)
		for rows.Next() {
			var row dueAction
			if err := rows.Scan(&row.id, &row.status, &row.stateVersion,
				&row.targetType, &row.targetID, &row.approvalGrant); err != nil {
				rows.Close()
				return 0, err
			}
			batch = append(batch, row)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return 0, err
		}
		rows.Close()
		if len(batch) == 0 {
			break
		}
		for _, row := range batch {
			tag, err := tx.Exec(ctx, `
UPDATE control_actions
SET status = $1,
    reason = $2,
    state_version = state_version + 1,
    completed_at = now(),
    updated_at = now()
WHERE organization_id = $3
  AND id = $4
  AND status = $5
  AND state_version = $6
  AND expires_at IS NOT NULL
  AND expires_at <= $7`,
				string(runtime.ActionExpired), actionExpiryReason,
				orgID, row.id, row.status, row.stateVersion, now.UTC())
			if err != nil {
				return 0, err
			}
			if tag.RowsAffected() == 0 {
				// 行锁持有期间状态与版本不应变化；CAS 未命中说明存在异常并发
				// 写入，放弃本事务而不是覆盖或重复处理。
				return 0, fmt.Errorf("%w: 动作 %s 过期 CAS 未命中", runtime.ErrActionStateConflict, row.id)
			}
			var seq int64
			if err := tx.QueryRow(ctx, `
SELECT COALESCE(MAX(seq), 0) + 1 FROM control_action_events WHERE action_id = $1`, row.id).Scan(&seq); err != nil {
				return 0, err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO control_action_events
  (organization_id, action_id, seq, event_type, from_status, to_status, actor_type, actor_id, reason, payload)
VALUES ($1, $2, $3, $4, $5, $6, 'system', '', $7, '{}')`,
				orgID, row.id, seq, runtime.ActionEventStatusTransition,
				row.status, string(runtime.ActionExpired), actionExpiryReason); err != nil {
				return 0, err
			}
			// 每个过期迁移在同一事务内追加链审计；审计失败回滚整批。
			if err := s.appendActionTransitionAuditTx(ctx, tx, orgID, actionTransitionAudit{
				TargetType:   row.targetType,
				TargetID:     row.targetID,
				ActionID:     row.id,
				ApprovalID:   row.approvalGrant,
				Source:       audit.SourceWorker,
				ActorType:    "system",
				Reason:       actionExpiryReason,
				FromStatus:   row.status,
				ToStatus:     string(runtime.ActionExpired),
				StateVersion: row.stateVersion + 1,
			}); err != nil {
				return 0, err
			}
			total++
		}
		if len(batch) < limit {
			break
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return total, nil
}

// ExpireDueActionsAll 跨组织扫描到期动作，逐组织调用 ExpireDueActions。
// 组织隔离由每个子事务的 organization_id 条件保证；任一组织失败返回已处理
// 数量与该错误，未处理的组织留待下一轮扫描（过期状态本身幂等）。
func (s *Store) ExpireDueActionsAll(ctx context.Context, now time.Time) (int64, error) {
	rows, err := s.pool.Query(ctx, `
SELECT DISTINCT organization_id
FROM control_actions
WHERE status IN `+actionExpiryDueStatusesSQL+`
  AND expires_at IS NOT NULL
  AND expires_at <= $1`, now.UTC())
	if err != nil {
		return 0, err
	}
	var orgIDs []string
	for rows.Next() {
		var orgID string
		if err := rows.Scan(&orgID); err != nil {
			rows.Close()
			return 0, err
		}
		orgIDs = append(orgIDs, orgID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	var total int64
	for _, orgID := range orgIDs {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := s.ExpireDueActions(ctx, orgID, now, defaultActionExpiryBatchSize)
		if err != nil {
			return total, fmt.Errorf("组织 %s 动作过期失败: %w", orgID, err)
		}
		total += n
	}
	return total, nil
}
