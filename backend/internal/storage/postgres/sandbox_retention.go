package postgres

import (
	"context"
	"time"
)

// DeleteExpiredAssessmentEvidence removes sandbox evidence and terminal sandbox
// queue rows for assessment runs whose Skill content retention window has
// elapsed. Non-terminal tasks are left to the sandbox queue so an in-flight or
// still-actionable execution is never deleted underneath a Worker; those tasks
// will fail closed as content_unavailable once the archive is gone.
//
// Deletion is driven by skill_contents.retention_until, not by the assessment
// run age: evidence may remain useful while the content is still retained.
func (s *Store) DeleteExpiredAssessmentEvidence(ctx context.Context, now time.Time) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var total int64
	// Evidence first: it references the assessment run and should disappear even
	// if a terminal queue row is kept for operator triage.
	tag, err := tx.Exec(ctx, `
DELETE FROM sandbox_runs sr
USING assessment_runs r, asset_versions v, skill_contents sc
WHERE sr.assessment_run_id = r.id AND sr.organization_id = r.organization_id
  AND v.id = r.asset_version_id AND v.organization_id = r.organization_id
  AND sc.organization_id = v.organization_id AND sc.sha256 = v.content_hash
  AND sc.retention_until IS NOT NULL AND sc.retention_until < $1`, now)
	if err != nil {
		return 0, err
	}
	total += tag.RowsAffected()

	tag, err = tx.Exec(ctx, `
DELETE FROM sandbox_tasks t
USING assessment_runs r, asset_versions v, skill_contents sc
WHERE t.assessment_run_id = r.id AND t.organization_id = r.organization_id
  AND v.id = r.asset_version_id AND v.organization_id = r.organization_id
  AND sc.organization_id = v.organization_id AND sc.sha256 = v.content_hash
  AND sc.retention_until IS NOT NULL AND sc.retention_until < $1
  AND t.state IN ('completed','failed','cancelled')`, now)
	if err != nil {
		return 0, err
	}
	total += tag.RowsAffected()

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return total, nil
}
