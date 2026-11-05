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
	var rawDetails []byte
	if err := tx.QueryRow(ctx, `SELECT attempt,state,execution_details FROM assessment_runs WHERE id=$1 AND organization_id=$2 FOR UPDATE`, run.ID, run.OrganizationID).Scan(&current, &currentState, &rawDetails); err != nil {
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

	// 合并旧 execution_details：瞬时失败重试只重跑快速阶段，不能覆盖此前已
	// 执行的沙箱阶段（stage_states.sandbox 与 sandbox 摘要）。只保留旧键，
	// 新阶段的同名键仍以本次结果为准。
	mergedDetails := mergeFastStageDetails(decodeExecutionDetails(rawDetails), details)
	state = protectSandboxStage(assessment.RunState(state), decodeExecutionDetails(rawDetails), details, mergedDetails)
	encoded, err := json.Marshal(mergedDetails)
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

// mergeFastStageDetails 保留旧执行详情中不与本次结果冲突的键；stage_states
// 逐项合并，新阶段同名键优先，旧阶段（如已执行的 sandbox）不会被删除。
func mergeFastStageDetails(existing, incoming map[string]any) map[string]any {
	merged := make(map[string]any, len(existing)+len(incoming))
	for key, value := range existing {
		merged[key] = value
	}
	for key, value := range incoming {
		merged[key] = value
	}
	oldStages := decodeStageStates(existing["stage_states"])
	newStages := decodeStageStates(incoming["stage_states"])
	if len(oldStages) > 0 || len(newStages) > 0 {
		stages := make(map[string]string, len(oldStages)+len(newStages))
		for key, value := range oldStages {
			stages[key] = value
		}
		for key, value := range newStages {
			stages[key] = value
		}
		merged["stage_states"] = stages
	}
	return merged
}

// protectSandboxStage 在快速阶段重试尝试写入终态时，如果旧执行详情里有本次
// 未重新计算的沙箱阶段，则按合并后的阶段重新聚合终态，避免 AI 瞬时重试把
// 失败/未激活的沙箱阶段覆盖成 completed。sandbox_pending 等中间态保持原值。
func protectSandboxStage(state assessment.RunState, existing, incoming, merged map[string]any) assessment.RunState {
	switch state {
	case assessment.RunCompleted, assessment.RunPartial, assessment.RunInconclusive:
	default:
		return state
	}
	newStages := decodeStageStates(incoming["stage_states"])
	if _, recalculated := newStages["sandbox"]; recalculated {
		return state
	}
	oldSandbox, ok := decodeStageStates(existing["stage_states"])["sandbox"]
	if !ok {
		return state
	}
	return assessment.FinalRunState(decodeStageStates(merged["stage_states"]), oldSandbox)
}
