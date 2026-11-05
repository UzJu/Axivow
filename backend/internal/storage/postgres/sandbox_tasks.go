package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// sandboxTaskColumns 与 sandboxTaskScan 必须保持一致。
const sandboxTaskColumns = `id, organization_id, assessment_run_id, content_hash, policy_revision,
  trigger_mode, origin, priority, state, attempt, failures, available_at,
  claimed_at, lease_expires_at, last_error`

// sandboxTaskColumnsT 是 claim 语句中带 t. 前缀的同一列清单，避免与 picked
// 的 id 产生歧义。
const sandboxTaskColumnsT = `t.id, t.organization_id, t.assessment_run_id, t.content_hash, t.policy_revision,
  t.trigger_mode, t.origin, t.priority, t.state, t.attempt, t.failures, t.available_at,
  t.claimed_at, t.lease_expires_at, t.last_error`

func scanSandboxTask(row rowScanner) (assessment.SandboxTask, error) {
	var task assessment.SandboxTask
	err := row.Scan(&task.ID, &task.OrganizationID, &task.AssessmentRunID, &task.ContentHash,
		&task.PolicyRevision, &task.TriggerMode, &task.Origin, &task.Priority,
		&task.State, &task.Attempt, &task.Failures, &task.AvailableAt,
		&task.ClaimedAt, &task.LeaseExpiresAt, &task.LastError)
	return task, err
}

// CreateSandboxTask 幂等入队：同一 run 与策略版本只保留一条任务。
func (s *Store) CreateSandboxTask(ctx context.Context, spec assessment.SandboxTaskSpec) (assessment.SandboxTask, error) {
	task, err := scanSandboxTask(s.pool.QueryRow(ctx, `
INSERT INTO sandbox_tasks
  (organization_id, assessment_run_id, content_hash, policy_revision, trigger_mode, origin, priority)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (assessment_run_id, policy_revision) DO UPDATE SET updated_at=now()
RETURNING `+sandboxTaskColumns,
		spec.OrganizationID, spec.AssessmentRunID, spec.ContentHash, spec.PolicyRevision,
		spec.TriggerMode, spec.Origin, spec.Priority))
	return task, err
}

// ClaimSandboxTask 领取下一条可执行任务并把对应 run 推进到 sandbox_running。
// 已过租约的 running 任务可被重新领取，attempt 递增。租户由任务的
// organization_id 携带，claim 本身是跨组织的 Worker 入口。
func (s *Store) ClaimSandboxTask(ctx context.Context) (assessment.SandboxTask, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return assessment.SandboxTask{}, err
	}
	defer tx.Rollback(ctx)

	task, err := scanSandboxTask(tx.QueryRow(ctx, `
WITH picked AS (
  SELECT t2.id
  FROM sandbox_tasks t2
  JOIN assessment_runs r2 ON r2.id=t2.assessment_run_id
  WHERE r2.state='sandbox_pending'
    AND ((t2.state IN ('queued','retry_wait') AND t2.available_at<=now())
      OR (t2.state='running' AND t2.lease_expires_at<now()))
  ORDER BY t2.priority ASC, t2.available_at ASC, t2.created_at ASC
  LIMIT 1
  FOR UPDATE OF t2 SKIP LOCKED
)
UPDATE sandbox_tasks t
SET state='running', attempt=attempt+1, claimed_at=now(),
    lease_expires_at=now()+interval '15 minutes', updated_at=now()
FROM picked p
WHERE t.id=p.id
RETURNING `+sandboxTaskColumnsT))
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.SandboxTask{}, assessment.ErrNotFound
	}
	if err != nil {
		return assessment.SandboxTask{}, err
	}

	tag, err := tx.Exec(ctx, `
UPDATE assessment_runs SET state='sandbox_running', claimed_at=now()
WHERE id=$1 AND organization_id=$2 AND state='sandbox_pending'`, task.AssessmentRunID, task.OrganizationID)
	if err != nil {
		return assessment.SandboxTask{}, err
	}
	if tag.RowsAffected() != 1 {
		// run 已被取消或推进，放弃本次领取，避免任务与 run 状态脱节。
		return assessment.SandboxTask{}, assessment.ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return assessment.SandboxTask{}, err
	}
	return task, nil
}

// ReleaseSandboxTask 把任务放回 retry_wait，并让 run 回到 sandbox_pending，
// 使下一次 claim 能重新领取同一任务。attempt 栅栏防止旧执行覆盖新状态。
func (s *Store) ReleaseSandboxTask(ctx context.Context, task assessment.SandboxTask, failures int, availableAt time.Time, reason string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
UPDATE sandbox_tasks
SET state='retry_wait', failures=$3, available_at=$4, last_error=$5, updated_at=now()
WHERE id=$1 AND organization_id=$2 AND attempt=$6 AND state='running'`,
		task.ID, task.OrganizationID, failures, availableAt, reason, task.Attempt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("sandbox task attempt no longer owns execution")
	}
	if _, err := tx.Exec(ctx, `
UPDATE assessment_runs SET state='sandbox_pending'
WHERE id=$1 AND organization_id=$2 AND state='sandbox_running'`, task.AssessmentRunID, task.OrganizationID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CancelSandboxTask 取消尚未进入终态的任务，已完成的执行结果不被改写。
func (s *Store) CancelSandboxTask(ctx context.Context, task assessment.SandboxTask, reason string) error {
	_, err := s.pool.Exec(ctx, `
UPDATE sandbox_tasks SET state='cancelled', last_error=$3, updated_at=now()
WHERE id=$1 AND organization_id=$2 AND state NOT IN ('completed','failed','cancelled')`,
		task.ID, task.OrganizationID, reason)
	return err
}
