package postgres

import (
	"context"
	"github.com/UzJu/Axivow/backend/internal/assessment"
)

func (s *Store) CancelAssessment(ctx context.Context, org, id string) (assessment.Run, error) {
	_, err := s.pool.Exec(ctx, `UPDATE assessment_runs SET state='cancelled',completed_at=now() WHERE organization_id=$1 AND id=$2 AND state IN ('queued','static_running','ai_running','sandbox_pending','sandbox_running')`, org, id)
	if err != nil {
		return assessment.Run{}, err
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
