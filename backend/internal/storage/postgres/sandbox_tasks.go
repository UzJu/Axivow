package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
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

// ClaimSandboxTask 领取下一条可执行任务并把对应 run 保持在/推进到
// sandbox_running。已过租约的 running 任务可被重新领取（run 可能仍是
// sandbox_running），attempt 递增使旧 attempt 的回写被栅栏拒绝；租约是唯一的
// 活跃执行凭据。租户由任务的 organization_id 携带，claim 本身是跨组织的
// Worker 入口。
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
  WHERE ((t2.state IN ('queued','retry_wait') AND t2.available_at<=now()
          AND r2.state='sandbox_pending')
      OR (t2.state='running' AND t2.lease_expires_at<now()
          AND r2.state IN ('sandbox_pending','sandbox_running')))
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
WHERE id=$1 AND organization_id=$2 AND state IN ('sandbox_pending','sandbox_running')`, task.AssessmentRunID, task.OrganizationID)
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
func (s *Store) ReleaseSandboxTask(ctx context.Context, task assessment.SandboxTask, failures int, availableAt time.Time, reason string, obs *sandbox.Observation) error {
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
	run, err := tx.Exec(ctx, `
UPDATE assessment_runs SET state='sandbox_pending'
WHERE id=$1 AND organization_id=$2 AND state='sandbox_running'`, task.AssessmentRunID, task.OrganizationID)
	if err != nil {
		return err
	}
	if obs != nil && run.RowsAffected() == 1 {
		if err := upsertSandboxObservation(ctx, tx, task, *obs); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// CancelSandboxTask 取消尚未进入终态的任务，并按快速阶段已有结果把 run
// 收敛到终态；已完成的执行结果不被改写。开关关闭或 run 取消时都走这里，
// 避免 run 永久停留在 sandbox_pending。
func (s *Store) CancelSandboxTask(ctx context.Context, task assessment.SandboxTask, reason string) error {
	return s.finalizeSandboxTask(ctx, task, "", reason)
}

// RunMaxSeverity 返回 run 已有 findings 的最高严重度；没有 finding 时返回
// 空串。用于 risk_findings 触发模式，不需要加载全部 findings。
func (s *Store) RunMaxSeverity(ctx context.Context, orgID, runID string) (assessment.Severity, error) {
	var rank int
	err := s.pool.QueryRow(ctx, `
SELECT COALESCE(MAX(CASE f.severity
    WHEN 'critical' THEN 5 WHEN 'high' THEN 4 WHEN 'medium' THEN 3
    WHEN 'low' THEN 2 WHEN 'info' THEN 1 ELSE 0 END), 0)
FROM assessment_runs r
LEFT JOIN findings f ON f.assessment_run_id=r.id AND f.organization_id=r.organization_id
WHERE r.id=$1 AND r.organization_id=$2
GROUP BY r.id`, runID, orgID).Scan(&rank)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", assessment.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	switch rank {
	case 5:
		return assessment.SeverityCritical, nil
	case 4:
		return assessment.SeverityHigh, nil
	case 3:
		return assessment.SeverityMedium, nil
	case 2:
		return assessment.SeverityLow, nil
	case 1:
		return assessment.SeverityInfo, nil
	}
	return "", nil
}

// RunStageStates 读取快速阶段写入 execution_details 的阶段状态。缺失时返回
// 空 map，由调用方按“无法判断”处理。
func (s *Store) RunStageStates(ctx context.Context, orgID, runID string) (map[string]string, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `
SELECT execution_details FROM assessment_runs WHERE id=$1 AND organization_id=$2`, runID, orgID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, assessment.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return decodeStageStates(decodeExecutionDetails(raw)["stage_states"]), nil
}

// RunState 返回 run 当前状态，供 Worker 在执行不可信内容前确认 run 仍等待沙箱。
func (s *Store) RunState(ctx context.Context, orgID, runID string) (assessment.RunState, error) {
	var state string
	err := s.pool.QueryRow(ctx, `
SELECT state FROM assessment_runs WHERE id=$1 AND organization_id=$2`, runID, orgID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", assessment.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return assessment.RunState(state), nil
}
