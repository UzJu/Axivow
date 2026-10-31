package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

func (s *Store) CreateRun(ctx context.Context, orgID, assetVersionID, requestHash string, detectors []string) (assessment.Run, error) {
	detJSON, err := json.Marshal(detectors)
	if err != nil {
		return assessment.Run{}, err
	}
	var id string
	err = s.pool.QueryRow(ctx, `
INSERT INTO assessment_runs (organization_id, asset_version_id, request_hash, detectors)
VALUES ($1, $2, $3, $4)
ON CONFLICT (asset_version_id, request_hash) DO UPDATE SET request_hash = EXCLUDED.request_hash
RETURNING id`,
		orgID, assetVersionID, requestHash, detJSON).Scan(&id)
	if err != nil {
		return assessment.Run{}, err
	}
	return s.GetRun(ctx, orgID, id)
}

func scanRun(row rowScanner) (assessment.Run, error) {
	var r assessment.Run
	var detectors []byte
	err := row.Scan(&r.ID, &r.OrganizationID, &r.AssetVersionID, &r.RequestHash, &r.State, &detectors, &r.Provider, &r.Model, &r.CreatedAt, &r.CompletedAt)
	if err != nil {
		return r, err
	}
	if len(detectors) > 0 {
		_ = json.Unmarshal(detectors, &r.Detectors)
	}
	return r, nil
}

func (s *Store) GetRun(ctx context.Context, orgID, runID string) (assessment.Run, error) {
	r, err := scanRun(s.pool.QueryRow(ctx, `
SELECT id, organization_id, asset_version_id, request_hash, state, detectors, provider, model, created_at, completed_at
FROM assessment_runs WHERE organization_id = $1 AND id = $2`, orgID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.Run{}, assessment.ErrNotFound
	}
	return r, err
}

func scanFinding(row rowScanner) (assessment.Finding, error) {
	var f assessment.Finding
	err := row.Scan(&f.ID, &f.OrganizationID, &f.AssessmentRunID, &f.AssetID, &f.AssetVersionID, &f.ContentHash,
		&f.Category, &f.Severity, &f.Confidence, &f.Detector, &f.DetectorVersion, &f.File, &f.Line, &f.EvidenceHash,
		&f.Trigger, &f.Impact, &f.Recommendation, &f.State, &f.AssigneeID, &f.Comment, &f.DueDate, &f.CreatedAt, &f.UpdatedAt)
	return f, err
}

const findingSelect = `
SELECT id, organization_id, assessment_run_id, asset_id, asset_version_id, content_hash,
       category, severity, confidence, detector, detector_version, file, line, evidence_hash,
       trigger, impact, recommendation, state, assignee_id, comment, due_date, created_at, updated_at
FROM findings`

func (s *Store) ListFindings(ctx context.Context, orgID, cursor string, limit int, filter assessment.FindingFilter) ([]assessment.Finding, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := findingSelect + ` WHERE organization_id = $1`
	args := []any{orgID}
	if filter.AssetID != "" {
		args = append(args, filter.AssetID)
		q += fmt.Sprintf(` AND asset_id = $%d`, len(args))
	}
	if filter.Severity != "" {
		args = append(args, string(filter.Severity))
		q += fmt.Sprintf(` AND severity = $%d`, len(args))
	}
	if filter.State != "" {
		args = append(args, string(filter.State))
		q += fmt.Sprintf(` AND state = $%d`, len(args))
	}
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []assessment.Finding
	for rows.Next() {
		f, err := scanFinding(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

func (s *Store) GetFinding(ctx context.Context, orgID, findingID string) (assessment.Finding, error) {
	f, err := scanFinding(s.pool.QueryRow(ctx, findingSelect+` WHERE organization_id = $1 AND id = $2`, orgID, findingID))
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.Finding{}, assessment.ErrNotFound
	}
	return f, err
}

func (s *Store) UpdateFinding(ctx context.Context, orgID, findingID string, patch assessment.FindingPatch) (assessment.Finding, error) {
	if _, err := s.GetFinding(ctx, orgID, findingID); err != nil {
		return assessment.Finding{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return assessment.Finding{}, err
	}
	defer tx.Rollback(ctx)

	if patch.State != nil {
		if _, err := tx.Exec(ctx, `UPDATE findings SET state = $1, updated_at = now() WHERE id = $2 AND organization_id = $3`, string(*patch.State), findingID, orgID); err != nil {
			return assessment.Finding{}, err
		}
	}
	if patch.AssigneeID != nil {
		if _, err := tx.Exec(ctx, `UPDATE findings SET assignee_id = $1, updated_at = now() WHERE id = $2 AND organization_id = $3`, *patch.AssigneeID, findingID, orgID); err != nil {
			return assessment.Finding{}, err
		}
	}
	if patch.Comment != nil {
		if _, err := tx.Exec(ctx, `UPDATE findings SET comment = $1, updated_at = now() WHERE id = $2 AND organization_id = $3`, *patch.Comment, findingID, orgID); err != nil {
			return assessment.Finding{}, err
		}
	}
	if patch.DueDate != nil {
		if _, err := tx.Exec(ctx, `UPDATE findings SET due_date = $1, updated_at = now() WHERE id = $2 AND organization_id = $3`, *patch.DueDate, findingID, orgID); err != nil {
			return assessment.Finding{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return assessment.Finding{}, err
	}
	return s.GetFinding(ctx, orgID, findingID)
}
