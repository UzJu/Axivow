package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

// sandboxRunRow 是回写沙箱结果时需要锁定的 run 归属信息。
type sandboxRunRow struct {
	State          string
	AssetID        string
	AssetVersionID string
	Details        map[string]any
}

// FinishSandboxTask 在一个事务内提交一次沙箱执行结果：attempt 栅栏、证据入库、
// 仅替换该 run 的沙箱 findings、任务完成、合并执行详情并重算终态。AI/静态
// findings（含人工处置）保持不变。
func (s *Store) FinishSandboxTask(ctx context.Context, task assessment.SandboxTask, obs sandbox.Observation, findings []assessment.Finding, stage string, details map[string]any) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := fenceSandboxTaskTx(ctx, tx, task); err != nil {
		return err
	}
	run, err := lockSandboxRunTx(ctx, tx, task.OrganizationID, task.AssessmentRunID)
	if err != nil {
		return err
	}
	if run.State == "cancelled" {
		return finishCancelledSandboxTaskTx(ctx, tx, task, "run_cancelled")
	}
	if run.State != "sandbox_pending" && run.State != "sandbox_running" {
		// run 已不在等待沙箱（例如被取消/清理），不覆盖终态，只收敛任务。
		return finishCancelledSandboxTaskTx(ctx, tx, task, "run_not_pending")
	}

	coverage, err := json.Marshal(obs.Coverage)
	if err != nil {
		return err
	}
	evidence, err := json.Marshal(obs.Evidence)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO sandbox_runs
  (organization_id, assessment_run_id, content_hash, policy_revision, attempt, state, activation,
   scenario_id, scenario_revision, harness_product, harness_version, image_digest,
   model_profile, model, termination_reason, coverage, evidence, evidence_hash,
   duration_ms, model_requests, input_tokens, output_tokens)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)
ON CONFLICT (assessment_run_id, policy_revision, attempt) DO UPDATE SET
  state=EXCLUDED.state, activation=EXCLUDED.activation, scenario_id=EXCLUDED.scenario_id,
  scenario_revision=EXCLUDED.scenario_revision, harness_product=EXCLUDED.harness_product,
  harness_version=EXCLUDED.harness_version, image_digest=EXCLUDED.image_digest,
  model_profile=EXCLUDED.model_profile, model=EXCLUDED.model,
  termination_reason=EXCLUDED.termination_reason, coverage=EXCLUDED.coverage,
  evidence=EXCLUDED.evidence, evidence_hash=EXCLUDED.evidence_hash,
  duration_ms=EXCLUDED.duration_ms, model_requests=EXCLUDED.model_requests,
  input_tokens=EXCLUDED.input_tokens, output_tokens=EXCLUDED.output_tokens, created_at=now()`,
		task.OrganizationID, task.AssessmentRunID, task.ContentHash, task.PolicyRevision, task.Attempt,
		obs.State, obs.Activation, obs.ScenarioID, obs.ScenarioRevision, obs.HarnessProduct,
		obs.HarnessVersion, obs.ImageDigest, obs.ModelProfile, obs.Model, obs.TerminationReason,
		coverage, evidence, obs.EvidenceHash, obs.DurationMS,
		obs.Usage.Requests, obs.Usage.InputTokens, obs.Usage.OutputTokens); err != nil {
		return err
	}

	// 只删除检测器为 sandbox 的旧结论；静态/AI findings 及其处置记录保留。
	if _, err := tx.Exec(ctx, `DELETE FROM findings WHERE assessment_run_id=$1 AND organization_id=$2 AND detector='sandbox'`,
		task.AssessmentRunID, task.OrganizationID); err != nil {
		return err
	}
	runRef := assessment.Run{ID: task.AssessmentRunID, OrganizationID: task.OrganizationID, AssetVersionID: run.AssetVersionID}
	for _, f := range findings {
		f.OrganizationID = task.OrganizationID
		f.AssessmentRunID = task.AssessmentRunID
		f.AssetID = run.AssetID
		version := run.AssetVersionID
		f.AssetVersionID = &version
		// 防御性回填：沙箱 finding 必须绑定本次任务的内容哈希，否则按哈希
		// 过滤的结构图/证据视图会静默丢弃没有显式设置 ContentHash 的覆盖缺口。
		if f.ContentHash == "" {
			f.ContentHash = task.ContentHash
		}
		if err := insertFindingTx(ctx, tx, runRef, f); err != nil {
			return err
		}
	}

	_, final := mergeSandboxDetails(run.Details, details, stage)
	encoded, err := json.Marshal(run.Details)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE assessment_runs SET state=$1, execution_details=$2,
  completed_at=CASE WHEN $1::text IN (`+terminalRunStatesSQL+`) THEN now() ELSE NULL END
WHERE id=$3 AND organization_id=$4`, final, encoded, task.AssessmentRunID, task.OrganizationID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE sandbox_tasks SET state='completed', last_error='', claimed_at=NULL, lease_expires_at=NULL, updated_at=now()
WHERE id=$1 AND organization_id=$2 AND attempt=$3`, task.ID, task.OrganizationID, task.Attempt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FailSandboxTask 在真实失败达到上限时把任务置 failed，并按现有阶段把 run
// 收敛到终态（沙箱阶段记为 failed）。
func (s *Store) FailSandboxTask(ctx context.Context, task assessment.SandboxTask, reason string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fenceSandboxTaskTx(ctx, tx, task); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE sandbox_tasks SET state='failed', last_error=$4, claimed_at=NULL, lease_expires_at=NULL, updated_at=now()
WHERE id=$1 AND organization_id=$2 AND attempt=$3`, task.ID, task.OrganizationID, task.Attempt, reason); err != nil {
		return err
	}
	if err := finalizeSandboxRunTx(ctx, tx, task, "failed", nil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SkipSandboxTask 记录风险模式未命中：取消任务、沙箱阶段记为 not_triggered，
// 并按快速阶段结果收敛 run 终态。
func (s *Store) SkipSandboxTask(ctx context.Context, task assessment.SandboxTask, reason string) error {
	return s.finalizeSandboxTask(ctx, task, "not_triggered", reason)
}

// finalizeSandboxTask 取消任务并把 run 从 sandbox_pending/sandbox_running
// 收敛到终态。sandboxStage 为空表示开关关闭、不记录沙箱阶段。
//
// 栅栏：running 任务必须匹配本次领取的 attempt，防止旧执行取消新 attempt；
// queued/retry_wait 任务没有活跃 attempt，仍允许取消（开关关闭时需要收敛
// 尚未领取的自动任务）。任务更新未命中时视为过期调用，不改写 run。
func (s *Store) finalizeSandboxTask(ctx context.Context, task assessment.SandboxTask, sandboxStage, reason string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
UPDATE sandbox_tasks SET state='cancelled', last_error=$3, claimed_at=NULL, lease_expires_at=NULL, updated_at=now()
WHERE id=$1 AND organization_id=$2
  AND ((state='running' AND attempt=$4) OR state IN ('queued','retry_wait'))`,
		task.ID, task.OrganizationID, reason, task.Attempt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		// 过期 attempt 或任务已是终态：不收敛 run，避免取消正在执行的新 attempt。
		return tx.Commit(ctx)
	}
	if err := finalizeSandboxRunTx(ctx, tx, task, sandboxStage, nil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// finalizeSandboxRunTx 锁定 run，合并阶段详情并写入终态；run 已取消或不在
// 沙箱阶段时保持原状态不变，避免取消/清理流程覆盖其他阶段的结论。
func finalizeSandboxRunTx(ctx context.Context, tx pgx.Tx, task assessment.SandboxTask, sandboxStage string, details map[string]any) error {
	run, err := lockSandboxRunTx(ctx, tx, task.OrganizationID, task.AssessmentRunID)
	if err != nil {
		return err
	}
	if run.State != "sandbox_pending" && run.State != "sandbox_running" {
		return nil
	}
	_, final := mergeSandboxDetails(run.Details, details, sandboxStage)
	encoded, err := json.Marshal(run.Details)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
UPDATE assessment_runs SET state=$1, execution_details=$2, completed_at=now()
WHERE id=$3 AND organization_id=$4`, final, encoded, task.AssessmentRunID, task.OrganizationID)
	return err
}

func finishCancelledSandboxTaskTx(ctx context.Context, tx pgx.Tx, task assessment.SandboxTask, reason string) error {
	if _, err := tx.Exec(ctx, `
UPDATE sandbox_tasks SET state='cancelled', last_error=$4, claimed_at=NULL, lease_expires_at=NULL, updated_at=now()
WHERE id=$1 AND organization_id=$2 AND attempt=$3`, task.ID, task.OrganizationID, task.Attempt, reason); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// fenceSandboxTaskTx 校验任务仍是本次领取的 running attempt。
func fenceSandboxTaskTx(ctx context.Context, tx pgx.Tx, task assessment.SandboxTask) error {
	var state string
	var attempt int
	err := tx.QueryRow(ctx, `
SELECT state, attempt FROM sandbox_tasks WHERE id=$1 AND organization_id=$2 FOR UPDATE`,
		task.ID, task.OrganizationID).Scan(&state, &attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.ErrNotFound
	}
	if err != nil {
		return err
	}
	if state != "running" || attempt != task.Attempt {
		return errors.New("sandbox task attempt no longer owns execution")
	}
	return nil
}

// lockSandboxRunTx 锁定 run 并读取回写 finding 需要的资产归属。
func lockSandboxRunTx(ctx context.Context, tx pgx.Tx, orgID, runID string) (sandboxRunRow, error) {
	var row sandboxRunRow
	var raw []byte
	err := tx.QueryRow(ctx, `
SELECT r.state, v.asset_id, r.asset_version_id, r.execution_details
FROM assessment_runs r
JOIN asset_versions v ON v.id=r.asset_version_id AND v.organization_id=r.organization_id
WHERE r.id=$1 AND r.organization_id=$2
FOR UPDATE OF r`, runID, orgID).Scan(&row.State, &row.AssetID, &row.AssetVersionID, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, assessment.ErrNotFound
	}
	if err != nil {
		return row, err
	}
	row.Details = decodeExecutionDetails(raw)
	return row, nil
}

// mergeSandboxDetails 合并执行详情而不是整体覆盖：保留快速阶段键，stage_states
// 逐项合并，沙箱阶段以本次结果为准（空值表示删除该阶段）。返回合并后的阶段
// 状态与按 spec 4.5 计算的终态。
func mergeSandboxDetails(details map[string]any, incoming map[string]any, sandboxStage string) (map[string]string, assessment.RunState) {
	if details == nil {
		details = map[string]any{}
	}
	for key, value := range incoming {
		if key == "stage_states" {
			continue
		}
		details[key] = value
	}
	stageStates := decodeStageStates(details["stage_states"])
	if incoming != nil {
		for key, value := range decodeStageStates(incoming["stage_states"]) {
			stageStates[key] = value
		}
	}
	if sandboxStage == "" {
		delete(stageStates, "sandbox")
	} else {
		stageStates["sandbox"] = sandboxStage
	}
	details["stage_states"] = stageStates
	return stageStates, assessment.FinalRunState(stageStates, sandboxStage)
}

func decodeExecutionDetails(raw []byte) map[string]any {
	details := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &details)
	}
	return details
}

func decodeStageStates(value any) map[string]string {
	out := map[string]string{}
	raw, ok := value.(map[string]any)
	if !ok {
		// execution_details 可能来自更早版本或测试序列化为 map[string]string。
		if typed, ok := value.(map[string]string); ok {
			for key, state := range typed {
				out[key] = state
			}
		}
		return out
	}
	for key, state := range raw {
		out[key] = fmt.Sprint(state)
	}
	return out
}

// GetSandboxEvidence 返回 run 最近一次（或指定 attempt）的沙箱证据，按组织
// 隔离；没有证据时返回 assessment.ErrNotFound。
func (s *Store) GetSandboxEvidence(ctx context.Context, orgID, runID string, attempt int) (assessment.SandboxEvidence, error) {
	var item assessment.SandboxEvidence
	var coverage, evidence []byte
	query := `
SELECT assessment_run_id, attempt, content_hash, policy_revision, state, activation,
       scenario_id, scenario_revision, harness_product, harness_version, image_digest,
       model_profile, model, termination_reason, duration_ms, coverage, evidence,
       evidence_hash, model_requests, input_tokens, output_tokens, created_at
FROM sandbox_runs WHERE organization_id=$1 AND assessment_run_id=$2`
	args := []any{orgID, runID}
	if attempt > 0 {
		query += ` AND attempt=$3`
		args = append(args, attempt)
	}
	query += ` ORDER BY created_at DESC, attempt DESC LIMIT 1`
	err := s.pool.QueryRow(ctx, query, args...).Scan(
		&item.RunID, &item.Attempt, &item.ContentHash, &item.PolicyRevision, &item.State, &item.Activation,
		&item.ScenarioID, &item.ScenarioRevision, &item.HarnessProduct, &item.HarnessVersion, &item.ImageDigest,
		&item.ModelProfile, &item.Model, &item.TerminationReason, &item.DurationMS, &coverage, &evidence,
		&item.EvidenceHash, &item.ModelRequests, &item.InputTokens, &item.OutputTokens, &item.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return item, assessment.ErrNotFound
	}
	if err != nil {
		return item, err
	}
	item.Coverage = json.RawMessage(coverage)
	item.Evidence = json.RawMessage(evidence)
	return item, nil
}
