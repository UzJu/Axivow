package postgres

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// CancelAssessment 取消 run，并在同一事务中把该 run 尚未结束的沙箱任务置为
// cancelled。领取条件要求 run 处于 sandbox_pending/sandbox_running，仅改 run
// 会让 queued/retry_wait/running 任务永远不可领取并占住队列。取消审计在事务
// 提交后 best-effort 写入（system actor），失败不影响取消结果。
func (s *Store) CancelAssessment(ctx context.Context, org, id string) (assessment.Run, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return assessment.Run{}, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `UPDATE assessment_runs SET state='cancelled',completed_at=now() WHERE organization_id=$1 AND id=$2 AND state IN ('queued','static_running','ai_running','sandbox_pending','sandbox_running')`, org, id); err != nil {
		return assessment.Run{}, err
	}
	rows, err := tx.Query(ctx, `
UPDATE sandbox_tasks
SET state='cancelled', last_error='run_cancelled', claimed_at=NULL, lease_expires_at=NULL, updated_at=now()
WHERE organization_id=$1 AND assessment_run_id=$2 AND state IN ('queued','retry_wait','running')
RETURNING id`, org, id)
	if err != nil {
		return assessment.Run{}, err
	}
	var cancelledTaskIDs []string
	for rows.Next() {
		var taskID string
		if err := rows.Scan(&taskID); err != nil {
			rows.Close()
			return assessment.Run{}, err
		}
		cancelledTaskIDs = append(cancelledTaskIDs, taskID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return assessment.Run{}, err
	}
	rows.Close()
	if err := tx.Commit(ctx); err != nil {
		return assessment.Run{}, err
	}
	for _, taskID := range cancelledTaskIDs {
		assessment.WriteSandboxCancelAudit(ctx, nil, s, org, assessment.SystemAuditActor, taskID, id, "run_cancelled")
	}
	return s.GetRun(ctx, org, id)
}

func (s *Store) AssessmentCancelled(ctx context.Context, org, id string, attempt int) (bool, error) {
	var state string
	var current int
	if err := s.pool.QueryRow(ctx, `SELECT state,attempt FROM assessment_runs WHERE organization_id=$1 AND id=$2`, org, id).Scan(&state, &current); err != nil {
		return true, err
	}
	return state == "cancelled" || current != attempt, nil
}
