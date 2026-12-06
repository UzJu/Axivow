package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func (s *Store) ListByAlert(ctx context.Context, orgID, alertID string, limit int) ([]judgment.Judgment, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, judgmentSelect+`
WHERE organization_id = $1 AND alert_id = $2
ORDER BY created_at DESC
LIMIT $3`, orgID, alertID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]judgment.Judgment, 0)
	for rows.Next() {
		item, err := scanJudgment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListBySession returns the newest judgments for one internal agent session
// (created_at DESC) plus a session-level summary. Count and max risk cover the
// whole session, not just the returned page; max risk mirrors the session list
// query by counting only malicious/suspicious verdicts.
func (s *Store) ListBySession(ctx context.Context, orgID, sessionID string, limit int) ([]judgment.Judgment, judgment.SessionJudgmentSummary, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	var summary judgment.SessionJudgmentSummary
	if err := s.pool.QueryRow(ctx, `
SELECT COUNT(*),
       COALESCE(MAX(risk_score) FILTER (WHERE verdict IN ('malicious','suspicious')), 0)
FROM runtime_judgments
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID).Scan(&summary.Count, &summary.MaxRiskScore); err != nil {
		return nil, judgment.SessionJudgmentSummary{}, err
	}
	rows, err := s.pool.Query(ctx, judgmentSelect+`
WHERE organization_id = $1 AND session_id = $2
ORDER BY created_at DESC, id DESC
LIMIT $3`, orgID, sessionID, limit)
	if err != nil {
		return nil, judgment.SessionJudgmentSummary{}, err
	}
	defer rows.Close()
	out := make([]judgment.Judgment, 0)
	for rows.Next() {
		item, err := scanJudgment(rows)
		if err != nil {
			return nil, judgment.SessionJudgmentSummary{}, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, judgment.SessionJudgmentSummary{}, err
	}
	if len(out) > 0 {
		summary.LatestVerdict = string(out[0].Verdict)
		latest := out[0].CreatedAt
		summary.LatestAt = &latest
	}
	return out, summary, nil
}

// ListForAlert returns judgments for one alert page: direct alert-linked
// results plus synchronous judgments that carry no alert id but match the
// alert's native session id. Alerts no longer carry rule ids.
func (s *Store) ListForAlert(ctx context.Context, orgID, alertID, sessionID string, limit int) ([]judgment.Judgment, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, judgmentSelect+`
WHERE organization_id = $1
  AND (alert_id = $2
       OR ($3 <> '' AND alert_id IS NULL AND session_id = $3))
ORDER BY created_at DESC
LIMIT $4`, orgID, alertID, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]judgment.Judgment, 0)
	for rows.Next() {
		item, err := scanJudgment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) Get(ctx context.Context, orgID, id string) (judgment.Judgment, error) {
	item, err := scanJudgment(s.pool.QueryRow(ctx, judgmentSelect+`
WHERE organization_id = $1 AND id = $2`, orgID, id))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return judgment.Judgment{}, runtime.ErrNotFound
	}
	return item, err
}

func (s *Store) AddFeedback(ctx context.Context, orgID string, f judgment.Feedback) (judgment.Feedback, error) {
	err := s.pool.QueryRow(ctx, `
INSERT INTO runtime_judgment_feedback (organization_id, judgment_id, actor_id, verdict, note)
SELECT $1, j.id, $3, $4, $5
FROM runtime_judgments j
WHERE j.organization_id = $1 AND j.id = $2
RETURNING id, organization_id, judgment_id, actor_id, verdict, note, created_at`,
		orgID, f.JudgmentID, f.ActorID, f.Verdict, f.Note,
	).Scan(&f.ID, &f.OrganizationID, &f.JudgmentID, &f.ActorID, &f.Verdict, &f.Note, &f.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return judgment.Feedback{}, runtime.ErrNotFound
	}
	return f, err
}

type judgmentScanner interface {
	Scan(...any) error
}

func scanJudgment(row judgmentScanner) (judgment.Judgment, error) {
	var j judgment.Judgment
	var categories, evidence, coverage, missing []byte
	var status, verdict, triggerKind string
	if err := row.Scan(
		&j.ID, &j.OrganizationID, &j.AlertID, &j.EventID, &j.SessionID, &j.EndpointID,
		&j.RuleID, &j.ControlPoint, &status, &verdict, &j.RiskScore, &j.Confidence,
		&categories, &evidence, &j.Rationale, &j.RecommendedAction, &j.ModelProfile,
		&j.ModelName, &j.ModelRevision, &j.PromptVersion, &j.ContextVersion,
		&j.PolicyVersion, &j.ContextHash, &triggerKind, &j.Shadow, &j.CacheHit,
		&j.InputTokens, &j.OutputTokens, &j.LatencyMS, &j.ErrorCode, &j.CreatedAt, &j.UpdatedAt,
		&coverage, &missing, &j.DetectionName, &j.ExperimentID, &j.Arm,
	); err != nil {
		return judgment.Judgment{}, err
	}
	j.Status = judgment.Status(status)
	j.Verdict = judgment.Verdict(verdict)
	j.TriggerKind = judgment.TriggerKind(triggerKind)
	if len(coverage) > 0 {
		j.ContextCoverage = json.RawMessage(coverage)
	}
	if len(missing) > 0 {
		if err := json.Unmarshal(missing, &j.MissingContext); err != nil {
			return judgment.Judgment{}, fmt.Errorf("解析模型 missing_context: %w", err)
		}
	}
	if err := json.Unmarshal(categories, &j.Categories); err != nil {
		return judgment.Judgment{}, fmt.Errorf("解析研判分类: %w", err)
	}
	if err := json.Unmarshal(evidence, &j.Evidence); err != nil {
		return judgment.Judgment{}, fmt.Errorf("解析研判证据: %w", err)
	}
	if j.Categories == nil {
		j.Categories = []string{}
	}
	if j.Evidence == nil {
		j.Evidence = []judgment.Evidence{}
	}
	return j, nil
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func nonNilEvidence(values []judgment.Evidence) []judgment.Evidence {
	if values == nil {
		return []judgment.Evidence{}
	}
	return values
}

func nullableText(value string) any {
	if value == "" {
		return nil
	}
	return value
}
