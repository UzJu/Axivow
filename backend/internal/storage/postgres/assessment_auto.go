package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

// ListAssetVersionIDsByHash 返回组织中内容哈希匹配的 skill 版本，最新优先。
// 一个哈希可能对应多个版本（同一内容被不同 skill 复用）；非 skill 版本不参与
// 自动评估。
func (s *Store) ListAssetVersionIDsByHash(ctx context.Context, orgID, contentHash string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
SELECT v.id FROM asset_versions v
JOIN assets a ON a.id=v.asset_id AND a.organization_id=v.organization_id
WHERE v.organization_id=$1 AND v.content_hash=$2 AND a.asset_type='skill'
ORDER BY v.created_at DESC`, orgID, contentHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CreateAutoRun 为自动评估创建 run；同一版本与请求哈希幂等复用已有 run。
// 只允许组织内 skill 资产版本入队。返回的 created 标识本次调用是否真正插入
// 了新行，调用方据此避免对幂等复用重复写审计。
func (s *Store) CreateAutoRun(ctx context.Context, orgID, versionID, requestHash, policyRevision, origin string, detectors []string, cfg assessment.RequestConfig) (assessment.Run, bool, error) {
	detJSON, err := json.Marshal(detectors)
	if err != nil {
		return assessment.Run{}, false, err
	}
	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		return assessment.Run{}, false, err
	}
	var id string
	created := true
	err = s.pool.QueryRow(ctx, `
INSERT INTO assessment_runs
  (organization_id, asset_version_id, request_hash, detectors, request_config, origin, policy_revision)
SELECT $1, v.id, $3, $4, $5, $6, $7
FROM asset_versions v
JOIN assets a ON a.id=v.asset_id AND a.organization_id=v.organization_id
WHERE v.id=$2 AND v.organization_id=$1 AND a.asset_type='skill'
ON CONFLICT (asset_version_id, request_hash) DO NOTHING
RETURNING id`, orgID, versionID, requestHash, detJSON, cfgJSON, origin, policyRevision).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		// 冲突复用或版本不存在：先按幂等键查回已有 run，查不到才是 404。
		created = false
		err = s.pool.QueryRow(ctx, `
SELECT id FROM assessment_runs
WHERE organization_id=$1 AND asset_version_id=$2 AND request_hash=$3`, orgID, versionID, requestHash).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.Run{}, false, assessment.ErrNotFound
	}
	if err != nil {
		return assessment.Run{}, false, err
	}
	run, err := s.GetRun(ctx, orgID, id)
	if err != nil {
		return assessment.Run{}, false, err
	}
	return run, created, nil
}

// CountAutoRunsSince 统计窗口内自动/回填创建的 run 数量，用于每小时限流。
func (s *Store) CountAutoRunsSince(ctx context.Context, orgID string, since time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM assessment_runs
WHERE organization_id=$1 AND origin IN ('auto','backfill') AND created_at >= $2`, orgID, since).Scan(&n)
	return n, err
}

// ListAutoAssessmentCandidates 返回尚未在当前策略版本下评估过的 skill 版本。
// 只要存在当前策略版本的任意 run（含 failed/cancelled）就算已评估：CreateAutoRun
// 按请求哈希幂等复用同一行，把失败 run 重新选为候选只会每轮占用 batch_limit
// 却无法创建新任务。瞬时失败由 RetryTransientAutoRuns 单独重试；内容缺失或
// 已过保留期的版本不进入候选。
func (s *Store) ListAutoAssessmentCandidates(ctx context.Context, orgID, policyRevision string, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT v.id FROM asset_versions v
JOIN assets a ON a.id=v.asset_id AND a.organization_id=v.organization_id
JOIN skill_contents sc ON sc.organization_id=v.organization_id AND sc.sha256=v.content_hash
WHERE v.organization_id=$1 AND a.asset_type='skill' AND v.content_hash<>''
  AND (sc.retention_until IS NULL OR sc.retention_until>now())
  AND NOT EXISTS (
    SELECT 1 FROM assessment_runs r
    WHERE r.organization_id=v.organization_id AND r.asset_version_id=v.id
      AND r.policy_revision=$2)
ORDER BY v.created_at ASC LIMIT $3`, orgID, policyRevision, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ListOrganizationIDs 返回全部组织，供自动评估扫描按组织遍历。
func (s *Store) ListOrganizationIDs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM organizations ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// RetryTransientAutoRuns 用 CAS 把瞬时失败的自动/回填 run 重置为 queued，
// 返回重置数量。仅重试模型不可用/超时与 Worker 自身执行错误；配置变更
// （configuration_changed）、未激活（not_exercised）和证据不完整不重试，
// 避免反复产生同样结论。attempt 保持在原值，由 ClaimNextRun 的 attempt<3
// 上限约束总执行次数。
func (s *Store) RetryTransientAutoRuns(ctx context.Context, orgID string, olderThan time.Time) (int, error) {
	tag, err := s.pool.Exec(ctx, `
UPDATE assessment_runs
SET state='queued', claimed_at=NULL, completed_at=NULL
WHERE organization_id=$1
  AND origin IN ('auto','backfill')
  AND state IN ('failed','inconclusive')
  AND attempt < 3
  AND completed_at IS NOT NULL AND completed_at < $2
  AND (
    execution_details->>'error' = 'assessment_execution_failed'
    OR execution_details->>'ai' IN ('model_provider_unavailable','model_timeout','model_unavailable')
    OR execution_details->'stage_states'->>'ai' IN ('unavailable','timeout')
  )`, orgID, olderThan)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// ListSandboxAppendCandidates 返回快速阶段已终态、没有当前沙箱策略版本任务，
// 且满足以下任一条件的 skill run：沙箱阶段缺失或为 deferred；或最近一次沙箱
// 任务绑定的是旧策略修订（eval_revision 递增后需要按新修订重新扫描）。已记录
// not_triggered 的 run 不再候选，避免每轮重复判定；内容缺失或已过保留期的
// 版本同样排除。
func (s *Store) ListSandboxAppendCandidates(ctx context.Context, orgID, sandboxPolicyRevision string, limit int) ([]assessment.Run, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT r.id, r.organization_id, r.asset_version_id, r.request_hash, r.state, r.detectors,
       r.provider, r.model, r.created_at, r.completed_at, r.attempt, r.execution_details,
       r.request_config, r.origin, r.policy_revision
FROM assessment_runs r
JOIN asset_versions v ON v.id=r.asset_version_id AND v.organization_id=r.organization_id
JOIN assets a ON a.id=v.asset_id AND a.organization_id=v.organization_id
JOIN skill_contents sc ON sc.organization_id=v.organization_id AND sc.sha256=v.content_hash
WHERE r.organization_id=$1
  AND a.asset_type='skill' AND v.content_hash<>''
  AND (sc.retention_until IS NULL OR sc.retention_until>now())
  AND r.state IN ('completed','partial','inconclusive')
  -- not_triggered 是已完成的风险判定，不因策略修订变化重扫，否则会挤占
  -- 新候选并每轮重复判定。
  AND COALESCE(r.execution_details->'stage_states'->>'sandbox','') <> 'not_triggered'
  AND (
    COALESCE(r.execution_details->'stage_states'->>'sandbox','') IN ('','deferred')
    OR (
      -- 最近一次沙箱任务使用旧策略修订：Runner 镜像/场景升级后需要重扫。
      SELECT t.policy_revision FROM sandbox_tasks t
      WHERE t.assessment_run_id=r.id
      ORDER BY t.created_at DESC, t.id DESC
      LIMIT 1
    ) <> $2
  )
  AND NOT EXISTS (
    SELECT 1 FROM sandbox_tasks t
    WHERE t.assessment_run_id=r.id AND t.policy_revision=$2)
ORDER BY r.created_at ASC LIMIT $3`, orgID, sandboxPolicyRevision, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []assessment.Run
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

// AppendSandboxTask 在一个事务内补建沙箱阶段：CAS 把 run 从终态置回
// sandbox_pending 并清空 completed_at，取消同 run 上旧策略版本的非终态任务，
// 再幂等创建新任务。CAS 未命中（run 已不是终态或已有当前策略版本任务）时
// 返回 false，避免并发 Sweeper 重复推进。
func (s *Store) AppendSandboxTask(ctx context.Context, spec assessment.SandboxTaskSpec) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
UPDATE assessment_runs SET state='sandbox_pending', claimed_at=NULL, completed_at=NULL
WHERE id=$1 AND organization_id=$2
  AND state IN ('completed','partial','inconclusive')
  AND NOT EXISTS (
    SELECT 1 FROM sandbox_tasks t
    WHERE t.assessment_run_id=assessment_runs.id AND t.policy_revision=$3)`,
		spec.AssessmentRunID, spec.OrganizationID, spec.PolicyRevision)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() != 1 {
		return false, tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `
UPDATE sandbox_tasks
SET state='cancelled', last_error='policy_revision_changed', claimed_at=NULL, lease_expires_at=NULL, updated_at=now()
WHERE assessment_run_id=$1 AND organization_id=$2
  AND policy_revision<>$3 AND state IN ('queued','retry_wait','running')`,
		spec.AssessmentRunID, spec.OrganizationID, spec.PolicyRevision); err != nil {
		return false, err
	}
	inserted, err := tx.Exec(ctx, `
INSERT INTO sandbox_tasks
  (organization_id, assessment_run_id, content_hash, policy_revision, trigger_mode, origin, priority)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (assessment_run_id, policy_revision) DO NOTHING`,
		spec.OrganizationID, spec.AssessmentRunID, spec.ContentHash, spec.PolicyRevision,
		spec.TriggerMode, spec.Origin, spec.Priority)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	// 只有真正插入队列行才算“新建任务”；幂等冲突不应触发 enqueue 审计。
	return inserted.RowsAffected() == 1, nil
}

// MarkSandboxStage 在终态 run 上记录沙箱阶段状态（not_triggered/deferred），
// 不创建任务。deferred 是覆盖缺口，按 spec 4.5 把终态重算为 partial/
// inconclusive，并写入一条 run 级 coverage.sandbox_deferred finding（同一 run
// 只保留一条，重复扫描不重复写入）；not_triggered 不构成缺口，按其余阶段重算
// （可能回到 completed）。存在当前策略版本任务或 run 不在终态时不改写，返回
// false。
func (s *Store) MarkSandboxStage(ctx context.Context, orgID, runID, sandboxPolicyRevision, stage string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
UPDATE assessment_runs
SET execution_details = jsonb_set(
      jsonb_set(
        jsonb_set(COALESCE(execution_details,'{}'::jsonb), '{stage_states}',
                  COALESCE(execution_details->'stage_states','{}'::jsonb), true),
        '{stage_states,sandbox}', to_jsonb($4::text), true),
      '{sandbox}', jsonb_build_object('state',$4::text), true),
    state = CASE
      WHEN $4::text NOT IN ('deferred','not_triggered') THEN state
      ELSE (
        SELECT CASE
          WHEN COUNT(*) FILTER (WHERE e.value='completed') = 0 THEN 'inconclusive'
          WHEN $4::text = 'deferred' THEN 'partial'
          WHEN COUNT(*) FILTER (WHERE e.value NOT IN ('completed','not_triggered')) > 0 THEN 'partial'
          ELSE 'completed'
        END
        FROM jsonb_each_text(COALESCE(execution_details->'stage_states','{}'::jsonb)) e
        WHERE e.key <> 'sandbox'
      )
    END
WHERE id=$1 AND organization_id=$2
  AND state IN ('completed','partial','inconclusive')
  AND NOT EXISTS (
    SELECT 1 FROM sandbox_tasks t
    WHERE t.assessment_run_id=assessment_runs.id AND t.policy_revision=$3)`,
		runID, orgID, sandboxPolicyRevision, stage)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() != 1 {
		return false, tx.Commit(ctx)
	}
	if stage == "deferred" {
		if err := insertDeferredCoverageFindingTx(ctx, tx, orgID, runID); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// insertDeferredCoverageFindingTx 为队列满而推迟的 run 写入一条覆盖缺口
// finding。NOT EXISTS 保证重复扫描只保留一条；沙箱任务真正执行后
// FinishSandboxTask 会按 detector='sandbox' 替换该缺口。
func insertDeferredCoverageFindingTx(ctx context.Context, tx pgx.Tx, orgID, runID string) error {
	const quote = "sandbox deferred: queue limit reached"
	_, err := tx.Exec(ctx, `
INSERT INTO findings
  (organization_id, assessment_run_id, asset_id, asset_version_id, content_hash,
   category, severity, confidence, detector, detector_version, file, line, quote,
   trigger, impact, recommendation, state)
SELECT r.organization_id, r.id, v.asset_id, r.asset_version_id, v.content_hash,
       'coverage.sandbox_deferred', 'low', 1, 'sandbox', $3, '@sandbox/transcript', NULL, $4,
       '沙箱队列已满，本次运行未执行沙箱。',
       '动态验证未执行，动态覆盖不完整，不能据此认定安全。',
       '队列有余量后重跑或等待自动补建沙箱任务。', 'open'
FROM assessment_runs r
JOIN asset_versions v ON v.id=r.asset_version_id AND v.organization_id=r.organization_id
WHERE r.id=$1 AND r.organization_id=$2
  AND NOT EXISTS (
    SELECT 1 FROM findings f
    WHERE f.organization_id=$2 AND f.assessment_run_id=$1
      AND f.detector='sandbox' AND f.category='coverage.sandbox_deferred')`,
		runID, orgID, sandbox.DetectorVersion, quote)
	return err
}

// CountSandboxQueue 返回全局 queued+retry_wait 的沙箱任务数，用于队列上限。
func (s *Store) CountSandboxQueue(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM sandbox_tasks WHERE state IN ('queued','retry_wait')`).Scan(&n)
	return n, err
}

// CountSandboxTasksSince 统计组织窗口内新建的自动/回填沙箱任务数；手动任务
// 不计入每小时配额。
func (s *Store) CountSandboxTasksSince(ctx context.Context, orgID string, since time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM sandbox_tasks
WHERE organization_id=$1 AND origin IN ('auto','backfill') AND created_at >= $2`, orgID, since).Scan(&n)
	return n, err
}

// CancelAutoSandboxTasks 取消组织内非手动、尚未领取的沙箱任务，返回实际取消
// 数量。供关闭沙箱的 API 在同一请求内清理队列，避免依赖下一轮 Sweeper。
func (s *Store) CancelAutoSandboxTasks(ctx context.Context, orgID, reason string) (int, error) {
	cancelled, err := s.cancelNonManualSandboxTasks(ctx, orgID, reason)
	return len(cancelled), err
}

// CancelNonManualSandboxTasks 取消组织内非手动、尚未领取的沙箱任务。每个任务
// 走 CancelSandboxTask，按快速阶段已有结果把 run 收敛到终态；已完成或运行中
// 的任务不改写。返回实际取消的任务，供调用方逐条写审计。
func (s *Store) CancelNonManualSandboxTasks(ctx context.Context, orgID string) ([]assessment.SandboxTask, error) {
	return s.cancelNonManualSandboxTasks(ctx, orgID, "sandbox_disabled")
}

func (s *Store) cancelNonManualSandboxTasks(ctx context.Context, orgID, reason string) ([]assessment.SandboxTask, error) {
	rows, err := s.pool.Query(ctx, `
SELECT `+sandboxTaskColumns+`
FROM sandbox_tasks
WHERE organization_id=$1 AND origin<>'manual' AND state IN ('queued','retry_wait')
ORDER BY created_at ASC`, orgID)
	if err != nil {
		return nil, err
	}
	var tasks []assessment.SandboxTask
	for rows.Next() {
		task, err := scanSandboxTask(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	cancelled := make([]assessment.SandboxTask, 0, len(tasks))
	var errs []error
	for _, task := range tasks {
		if err := s.CancelSandboxTask(ctx, task, reason); err != nil {
			errs = append(errs, fmt.Errorf("cancel sandbox task %s: %w", task.ID, err))
			continue
		}
		// 并发 Worker 可能在查询后领取了任务，finalize 对过期 attempt 幂等返回 nil；
		// 只有状态确实变为 cancelled 才计入结果，避免写虚假取消审计。
		var state string
		if err := s.pool.QueryRow(ctx, `
SELECT state FROM sandbox_tasks WHERE id=$1 AND organization_id=$2`, task.ID, orgID).Scan(&state); err != nil {
			errs = append(errs, fmt.Errorf("read cancelled sandbox task %s: %w", task.ID, err))
			continue
		}
		if state == "cancelled" {
			cancelled = append(cancelled, task)
		}
	}
	return cancelled, errors.Join(errs...)
}
