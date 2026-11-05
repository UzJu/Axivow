package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// terminalRunStates 是允许写入 completed_at 的终态；sandbox_pending 等中间态
// 的时间戳必须保持 NULL，避免控制台把未完成的运行显示成已结束。
const terminalRunStatesSQL = `'completed','partial','inconclusive','failed','cancelled'`

// CompleteFastStage 在一个事务内提交快速阶段（static/AI）结果：替换 findings、
// 写入阶段状态，并在需要沙箱时创建 sandbox_tasks 任务，把 run 置为
// sandbox_pending 且不写 completed_at。任务创建与 run 推进同事务，进程崩溃
// 不会留下“run 等待沙箱但队列里没有任务”的状态。
//
// 返回的 created 表示本次事务是否真正插入了 sandbox_tasks 行；调用方只应在
// created=true 时写 assessment.sandbox.enqueue 审计。run 已取消或任务发生
// 幂等冲突时返回 false。
func (s *Store) CompleteFastStage(ctx context.Context, run assessment.Run, findings []assessment.Finding, state assessment.RunState, details map[string]any, task *assessment.SandboxTaskSpec) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	var current int
	var currentState string
	if err := tx.QueryRow(ctx, `SELECT attempt,state FROM assessment_runs WHERE id=$1 AND organization_id=$2 FOR UPDATE`, run.ID, run.OrganizationID).Scan(&current, &currentState); err != nil {
		return false, err
	}
	if currentState == "cancelled" {
		return false, nil
	}
	// 只允许快速阶段持有的执行状态；sandbox_* 属于沙箱队列的租约。
	if current != run.Attempt || (currentState != "static_running" && currentState != "ai_running") {
		return false, errors.New("assessment attempt no longer owns execution")
	}

	if _, err := tx.Exec(ctx, `DELETE FROM findings WHERE assessment_run_id=$1 AND organization_id=$2`, run.ID, run.OrganizationID); err != nil {
		return false, err
	}
	for _, f := range findings {
		if err := insertFindingTx(ctx, tx, run, f); err != nil {
			return false, err
		}
	}

	encoded, err := json.Marshal(details)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE assessment_runs SET state=$1,execution_details=$2,completed_at=CASE WHEN $1::text IN (`+terminalRunStatesSQL+`) THEN now() ELSE NULL END WHERE id=$3 AND organization_id=$4`, state, encoded, run.ID, run.OrganizationID); err != nil {
		return false, err
	}

	created := false
	if task != nil {
		if task.OrganizationID != run.OrganizationID || task.AssessmentRunID != run.ID {
			return false, errors.New("sandbox task scope mismatch")
		}
		tag, err := tx.Exec(ctx, `
INSERT INTO sandbox_tasks (organization_id, assessment_run_id, content_hash, policy_revision, trigger_mode, origin, priority)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (assessment_run_id, policy_revision) DO NOTHING`,
			task.OrganizationID, task.AssessmentRunID, task.ContentHash, task.PolicyRevision, task.TriggerMode, task.Origin, task.Priority)
		if err != nil {
			return false, err
		}
		created = tag.RowsAffected() == 1
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return created, nil
}
