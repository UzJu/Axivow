package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/UzJu/Axivow/backend/internal/assessment"
)

func (s *Store) ListAssetAssessmentRuns(ctx context.Context, org, asset string) ([]assessment.Run, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.id,r.organization_id,r.asset_version_id,r.request_hash,r.state,r.detectors,r.provider,r.model,r.created_at,r.completed_at,r.attempt,r.execution_details,r.request_config,r.origin,r.policy_revision FROM assessment_runs r JOIN asset_versions v ON v.id=r.asset_version_id AND v.organization_id=r.organization_id WHERE r.organization_id=$1 AND v.asset_id=$2 ORDER BY r.created_at DESC,r.id DESC LIMIT 30`, org, asset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []assessment.Run
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

func (s *Store) UpdateAssessmentProgress(ctx context.Context, run assessment.Run, phase string, details map[string]any) error {
	encoded, err := json.Marshal(details)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE assessment_runs SET state=$1,execution_details=$2 WHERE id=$3 AND organization_id=$4 AND attempt=$5 AND state IN ('static_running','ai_running','sandbox_running')`, phase, encoded, run.ID, run.OrganizationID, run.Attempt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("assessment no longer active")
	}
	return nil
}
