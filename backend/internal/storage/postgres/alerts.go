package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// alertSelect reads one alert row plus its newest judgment. The lateral join
// matches a judgment either by its direct alert link (asynchronous worker
// result) or, for synchronous judgments without an alert id, by the alert's
// native session id and rule id. Only the latest match is attached.
//
// The two match arms are separate UNION ALL branches so each uses its own
// index: the aggregation_version>=2 path is a primary-key probe on
// latest_judgment_id, and the legacy path is gated by aggregation_version<2
// and resolves alert_id / session_id through their indexes. A single OR
// predicate degenerated into scanning runtime_judgments for every alert row.
//
// The alert table stays unqualified and the lateral columns carry a
// judgment_ prefix so the WHERE/ORDER BY fragments appended by GetAlert and
// ListAlerts remain unambiguous.
const alertSelect = `SELECT id, organization_id, dedup_key, protection_id,
       severity, category, control_point, decision_action,
       reason, evidence, status, assignee_id, count, first_seen, last_seen,
       evidence_event_ids, effect_status, policy_version, model_version, scope,
       exception_id, triage_comment, created_at, updated_at,
       COALESCE(asset_id::text, ''), COALESCE(asset_version_id::text, ''), asset_link_source,
       detection_name, aggregation_version, detection_key, shadow, peak_severity,
       first_detection_name, latest_detection_name, COALESCE(latest_judgment_id::text, ''),
       j.judgment_id, j.judgment_status, j.judgment_verdict, j.judgment_risk_score,
       j.judgment_confidence, j.judgment_recommended_action, j.judgment_trigger_kind,
       j.judgment_error_code, j.judgment_shadow, j.judgment_created_at, j.judgment_stale,
       experiment_id, arm
FROM runtime_alerts
LEFT JOIN LATERAL (
    SELECT b.id::text AS judgment_id,
           b.status AS judgment_status,
           COALESCE(b.verdict, '') AS judgment_verdict,
           b.risk_score AS judgment_risk_score,
           b.confidence AS judgment_confidence,
           b.recommended_action AS judgment_recommended_action,
           b.trigger_kind AS judgment_trigger_kind,
           b.error_code AS judgment_error_code,
           b.shadow AS judgment_shadow,
           b.created_at AS judgment_created_at,
           (b.created_at < runtime_alerts.last_seen) AS judgment_stale
    FROM (
        (SELECT j.id, j.status, j.verdict, j.risk_score, j.confidence,
                j.recommended_action, j.trigger_kind, j.error_code, j.shadow, j.created_at
         FROM runtime_judgments j
         WHERE j.organization_id = runtime_alerts.organization_id
           AND j.id = runtime_alerts.latest_judgment_id
         LIMIT 1)
        UNION ALL
        (SELECT j.id, j.status, j.verdict, j.risk_score, j.confidence,
                j.recommended_action, j.trigger_kind, j.error_code, j.shadow, j.created_at
         FROM runtime_judgments j
         WHERE runtime_alerts.aggregation_version < 2
           AND j.organization_id = runtime_alerts.organization_id
           AND (j.alert_id = runtime_alerts.id
                OR (j.alert_id IS NULL
                    AND (COALESCE(runtime_alerts.scope->>'session_id', '') <> ''
                         OR COALESCE(runtime_alerts.scope->>'runtime_session_id', '') <> '')
                    AND (j.session_id = runtime_alerts.scope->>'session_id'
                         OR j.session_id = runtime_alerts.scope->>'runtime_session_id')))
         ORDER BY j.created_at DESC, j.id DESC
         LIMIT 1)
    ) b
    ORDER BY b.created_at DESC, b.id DESC
    LIMIT 1
) j ON true`

// alertUpsertSQL aggregates repeated hits on one active dedup key. The
// partial-index predicate must stay identical to migration 00024 so PostgreSQL
// can infer the conflict target. Closed alerts keep their history; a later hit
// inserts a fresh active row instead of reviving them.
//
// Asset linkage from later hits only fills empty columns: an alert that already
// carries a direct (agent/backend) link is never repointed by an inferred or
// ambiguous later hit.
const alertUpsertSQL = `
INSERT INTO runtime_alerts
  (organization_id, dedup_key, protection_id, severity,
   category, control_point, decision_action, reason, evidence, status,
   count, first_seen, last_seen, evidence_event_ids, effect_status, policy_version,
   model_version, scope, exception_id, asset_id, asset_version_id, asset_link_source,
   detection_name, aggregation_version, detection_key, shadow, peak_severity,
   first_detection_name, latest_detection_name, latest_judgment_id,
   experiment_id, arm)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14,
        $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27,
        $28, $29, NULLIF($30, '')::uuid, $31, $32)
ON CONFLICT (organization_id, dedup_key)
  WHERE status IN ('open', 'triaged', 'remediation_requested')
DO UPDATE SET
  count = runtime_alerts.count + EXCLUDED.count,
  first_seen = LEAST(runtime_alerts.first_seen, EXCLUDED.first_seen),
  last_seen = GREATEST(runtime_alerts.last_seen, EXCLUDED.last_seen),
  evidence_event_ids = (
    SELECT COALESCE(jsonb_agg(DISTINCT elem), '[]'::jsonb)
    FROM jsonb_array_elements(runtime_alerts.evidence_event_ids || EXCLUDED.evidence_event_ids) AS elem
  ),
  protection_id = EXCLUDED.protection_id,
  severity = CASE
    WHEN axivow_severity_rank(EXCLUDED.severity) > axivow_severity_rank(runtime_alerts.severity) THEN EXCLUDED.severity
    ELSE runtime_alerts.severity END,
  category = CASE WHEN EXCLUDED.category <> '' THEN EXCLUDED.category ELSE runtime_alerts.category END,
  control_point = CASE WHEN EXCLUDED.control_point <> '' THEN EXCLUDED.control_point ELSE runtime_alerts.control_point END,
  decision_action = CASE
    WHEN runtime_alerts.decision_action = 'denied' AND EXCLUDED.decision_action = 'would_block' THEN runtime_alerts.decision_action
    ELSE EXCLUDED.decision_action END,
  reason = CASE WHEN runtime_alerts.reason = '' THEN EXCLUDED.reason ELSE runtime_alerts.reason END,
  evidence = CASE WHEN EXCLUDED.evidence <> '[]'::jsonb THEN EXCLUDED.evidence ELSE runtime_alerts.evidence END,
  effect_status = CASE
    WHEN runtime_alerts.effect_status = 'enforced' AND EXCLUDED.effect_status = 'not_applied' THEN runtime_alerts.effect_status
    WHEN EXCLUDED.effect_status <> '' THEN EXCLUDED.effect_status
    ELSE runtime_alerts.effect_status END,
  policy_version = EXCLUDED.policy_version,
  model_version = EXCLUDED.model_version,
  scope = EXCLUDED.scope,
  asset_id = COALESCE(runtime_alerts.asset_id, EXCLUDED.asset_id),
  asset_version_id = COALESCE(runtime_alerts.asset_version_id, EXCLUDED.asset_version_id),
  asset_link_source = CASE
    WHEN runtime_alerts.asset_id IS NULL AND EXCLUDED.asset_id IS NOT NULL THEN EXCLUDED.asset_link_source
    WHEN runtime_alerts.asset_link_source = '' THEN EXCLUDED.asset_link_source
    ELSE runtime_alerts.asset_link_source END,
  detection_name = CASE WHEN runtime_alerts.detection_name = '' THEN EXCLUDED.detection_name ELSE runtime_alerts.detection_name END,
  aggregation_version = GREATEST(runtime_alerts.aggregation_version, EXCLUDED.aggregation_version),
  detection_key = CASE WHEN EXCLUDED.detection_key <> '' THEN EXCLUDED.detection_key ELSE runtime_alerts.detection_key END,
  shadow = runtime_alerts.shadow AND EXCLUDED.shadow,
  peak_severity = CASE
    WHEN axivow_severity_rank(EXCLUDED.peak_severity) > axivow_severity_rank(runtime_alerts.peak_severity) THEN EXCLUDED.peak_severity
    ELSE runtime_alerts.peak_severity END,
  first_detection_name = CASE WHEN runtime_alerts.first_detection_name = '' THEN EXCLUDED.first_detection_name ELSE runtime_alerts.first_detection_name END,
  latest_detection_name = CASE WHEN EXCLUDED.latest_detection_name <> '' THEN EXCLUDED.latest_detection_name ELSE runtime_alerts.latest_detection_name END,
  latest_judgment_id = COALESCE(EXCLUDED.latest_judgment_id, runtime_alerts.latest_judgment_id),
  -- Experiment alerts use a distinct dedup key, so a conflict always shares the
  -- same attribution; writing it again keeps the row self-describing.
  experiment_id = EXCLUDED.experiment_id,
  arm = EXCLUDED.arm,
  updated_at = now()
RETURNING id`

func scanAlert(row rowScanner) (runtime.Alert, error) {
	var a runtime.Alert
	var evidenceIDs, evidence, scope []byte
	var judgmentID, judgmentStatus, judgmentVerdict, judgmentAction, judgmentTrigger, judgmentError *string
	var judgmentRisk *int
	var judgmentConfidence *float64
	var judgmentShadow, judgmentStale *bool
	var judgmentCreatedAt *time.Time
	if err := row.Scan(
		&a.ID, &a.OrganizationID, &a.DedupKey, &a.ProtectionID,
		&a.Severity, &a.Category, &a.ControlPoint,
		&a.DecisionAction, &a.Reason, &evidence,
		&a.Status, &a.AssigneeID, &a.Count, &a.FirstSeen, &a.LastSeen,
		&evidenceIDs, &a.EffectStatus, &a.PolicyVersion, &a.ModelVersion, &scope,
		&a.ExceptionID, &a.Comment, &a.CreatedAt, &a.UpdatedAt,
		&a.AssetID, &a.AssetVersionID, &a.AssetLinkSource,
		&a.DetectionName, &a.AggregationVersion, &a.DetectionKey, &a.Shadow, &a.PeakSeverity,
		&a.FirstDetectionName, &a.LatestDetectionName, &a.LatestJudgmentID,
		&judgmentID, &judgmentStatus, &judgmentVerdict, &judgmentRisk,
		&judgmentConfidence, &judgmentAction, &judgmentTrigger,
		&judgmentError, &judgmentShadow, &judgmentCreatedAt, &judgmentStale,
		&a.ExperimentID, &a.Arm,
	); err != nil {
		return runtime.Alert{}, err
	}
	if judgmentID != nil && judgmentStatus != nil && judgmentCreatedAt != nil {
		a.Judgment = &runtime.AlertJudgmentSummary{
			ID:                *judgmentID,
			Status:            *judgmentStatus,
			Verdict:           stringOrEmpty(judgmentVerdict),
			RiskScore:         intOrZero(judgmentRisk),
			Confidence:        floatOrZero(judgmentConfidence),
			RecommendedAction: stringOrEmpty(judgmentAction),
			TriggerKind:       stringOrEmpty(judgmentTrigger),
			ErrorCode:         stringOrEmpty(judgmentError),
			Shadow:            judgmentShadow != nil && *judgmentShadow,
			CreatedAt:         *judgmentCreatedAt,
			Stale:             judgmentStale != nil && *judgmentStale,
		}
	}
	a.EvidenceEventIDs = []string{}
	if len(evidenceIDs) > 0 {
		if err := json.Unmarshal(evidenceIDs, &a.EvidenceEventIDs); err != nil {
			return runtime.Alert{}, fmt.Errorf("解析 evidence_event_ids: %w", err)
		}
	}
	a.Evidence = []string{}
	if len(evidence) > 0 {
		if err := json.Unmarshal(evidence, &a.Evidence); err != nil {
			return runtime.Alert{}, fmt.Errorf("解析 evidence: %w", err)
		}
	}
	if len(scope) > 0 {
		if err := json.Unmarshal(scope, &a.Scope); err != nil {
			return runtime.Alert{}, fmt.Errorf("解析 scope: %w", err)
		}
	}
	return a, nil
}

// alertArgs normalizes an alert and returns the positional upsert arguments.
func alertArgs(orgID string, a runtime.Alert) ([]any, error) {
	if a.Status == "" {
		a.Status = runtime.AlertOpen
	}
	if !runtime.ValidAlertStatus(a.Status) {
		return nil, runtime.ErrInvalidAlertPatch
	}
	if a.Count <= 0 {
		a.Count = 1
	}
	evidence := a.EvidenceEventIDs
	if evidence == nil {
		evidence = []string{}
	}
	evidenceJSON, err := json.Marshal(evidence)
	if err != nil {
		return nil, err
	}
	findingEvidence := a.Evidence
	if findingEvidence == nil {
		findingEvidence = []string{}
	}
	findingEvidenceJSON, err := json.Marshal(findingEvidence)
	if err != nil {
		return nil, err
	}
	scopeJSON, err := json.Marshal(a.Scope)
	if err != nil {
		return nil, err
	}
	return []any{
		orgID, a.DedupKey, a.ProtectionID, a.Severity,
		a.Category, a.ControlPoint, a.DecisionAction, a.Reason,
		findingEvidenceJSON, string(a.Status), a.Count, a.FirstSeen, a.LastSeen,
		evidenceJSON, a.EffectStatus, a.PolicyVersion, a.ModelVersion, scopeJSON,
		a.ExceptionID, nullableID(a.AssetID), nullableID(a.AssetVersionID), a.AssetLinkSource,
		a.DetectionName, a.AggregationVersion, a.DetectionKey, a.Shadow, a.PeakSeverity,
		a.FirstDetectionName, a.LatestDetectionName, a.LatestJudgmentID,
		a.ExperimentID, a.Arm,
	}, nil
}

// alertExecutionPayload is the bounded projection of a policy-decision event
// that reports the endpoint's actual execution result for an existing AI
// alert. Rule hits no longer create alerts; the decision event only records
// execution evidence on an alert that already exists.
type alertExecutionPayload struct {
	AlertID         string `json:"alert_id"`
	Action          string `json:"action"`
	ExecutionStatus string `json:"execution_status"`
	PolicyVersion   string `json:"policy_version"`
}

// recordAlertExecution updates an existing AI alert in place with the actual
// execution result reported by the endpoint. It never creates an alert. The
// action gate keeps detected/unknown decisions out of the alert lifecycle.
func recordAlertExecution(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event) error {
	if e.NativeEventName != decisionEventName || len(e.NormalizedJSON) == 0 {
		return nil
	}
	var d alertExecutionPayload
	if err := json.Unmarshal(e.NormalizedJSON, &d); err != nil || strings.TrimSpace(d.AlertID) == "" {
		return nil
	}
	switch d.Action {
	case "denied", "redacted", "would_block", "would_redact":
	default:
		return nil
	}
	seen := e.ObservedAt
	if seen.IsZero() {
		seen = time.Now().UTC()
	}
	_, err := tx.Exec(ctx, `
UPDATE runtime_alerts
SET decision_action = CASE
      WHEN decision_action = 'denied' AND $3 = 'would_block' THEN decision_action
      ELSE $3 END,
    effect_status = CASE
      WHEN effect_status = 'enforced' AND $4 = 'not_applied' THEN effect_status
      ELSE $4 END,
    policy_version = CASE WHEN $5 <> '' THEN $5 ELSE policy_version END,
    last_seen = GREATEST(last_seen, LEAST($6, now())),
    evidence_event_ids = (
      SELECT COALESCE(jsonb_agg(DISTINCT elem), '[]'::jsonb)
      FROM jsonb_array_elements(evidence_event_ids || to_jsonb(ARRAY[$7]::text[])) AS elem
    ),
    updated_at = now()
WHERE organization_id = $1 AND id = $2
  AND status IN ('open', 'triaged', 'remediation_requested')
  AND COALESCE(scope->>'endpoint_id', '') = $8
  AND COALESCE(scope->>'agent_product', '') = $9`,
		orgID, strings.TrimSpace(d.AlertID), d.Action, d.ExecutionStatus,
		d.PolicyVersion, seen, e.EventID, e.EndpointID, e.AgentProduct)
	return err
}

func (s *Store) UpsertAlert(ctx context.Context, orgID string, a runtime.Alert) (runtime.Alert, error) {
	args, err := alertArgs(orgID, a)
	if err != nil {
		return runtime.Alert{}, err
	}
	var id string
	if err := s.pool.QueryRow(ctx, alertUpsertSQL, args...).Scan(&id); err != nil {
		return runtime.Alert{}, err
	}
	return s.GetAlert(ctx, orgID, id)
}

func (s *Store) GetAlert(ctx context.Context, orgID, alertID string) (runtime.Alert, error) {
	a, err := scanAlert(s.pool.QueryRow(ctx, alertSelect+`
WHERE organization_id = $1 AND id = $2`, orgID, alertID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return runtime.Alert{}, runtime.ErrNotFound
	}
	return a, err
}

func (s *Store) ListAlerts(ctx context.Context, orgID string, filter runtime.AlertFilter) (runtime.AlertPage, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	where := ` WHERE organization_id = $1`
	args := []any{orgID}
	if filter.Status != "" {
		args = append(args, string(filter.Status))
		where += fmt.Sprintf(` AND status = $%d`, len(args))
	}
	if filter.Severity != "" {
		args = append(args, filter.Severity)
		where += fmt.Sprintf(` AND severity = $%d`, len(args))
	}
	if filter.ProtectionID != "" {
		args = append(args, filter.ProtectionID)
		where += fmt.Sprintf(` AND protection_id = $%d`, len(args))
	}
	if filter.EndpointID != "" {
		args = append(args, filter.EndpointID)
		where += fmt.Sprintf(` AND scope->>'endpoint_id' = $%d`, len(args))
	}
	if filter.SessionID != "" {
		args = append(args, filter.SessionID)
		// Callers may pass either the adapter-native session id or the Backend's
		// internal agent_sessions id; both must reach the same alert.
		where += fmt.Sprintf(` AND (scope->>'session_id' = $%d OR scope->>'runtime_session_id' = $%d)`, len(args), len(args))
	}
	if filter.ExperimentID != "" {
		args = append(args, filter.ExperimentID)
		where += fmt.Sprintf(` AND experiment_id = $%d`, len(args))
	}
	if filter.Arm != "" {
		args = append(args, filter.Arm)
		where += fmt.Sprintf(` AND arm = $%d`, len(args))
	}
	if filter.AgentProduct != "" {
		args = append(args, filter.AgentProduct)
		where += fmt.Sprintf(` AND scope->>'agent_product' = $%d`, len(args))
	}
	if filter.Query != "" {
		// Case-insensitive substring search. The pattern is bound as one
		// parameter and reused; user input is never concatenated into SQL.
		args = append(args, "%"+filter.Query+"%")
		pattern := fmt.Sprintf("$%d", len(args))
		where += ` AND (id::text ILIKE ` + pattern +
			` OR dedup_key ILIKE ` + pattern +
			` OR detection_name ILIKE ` + pattern +
			` OR latest_detection_name ILIKE ` + pattern +
			` OR reason ILIKE ` + pattern +
			` OR COALESCE(scope->>'endpoint_id', '') ILIKE ` + pattern +
			` OR COALESCE(scope->>'session_id', '') ILIKE ` + pattern +
			` OR COALESCE(scope->>'runtime_session_id', '') ILIKE ` + pattern +
			` OR COALESCE(scope->>'agent_product', '') ILIKE ` + pattern + `)`
	}

	page := runtime.AlertPage{Items: []runtime.Alert{}, Limit: limit, Offset: offset}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM runtime_alerts`+where, args...).Scan(&page.Total); err != nil {
		return runtime.AlertPage{}, err
	}

	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, alertSelect+where+
		fmt.Sprintf(` ORDER BY last_seen DESC, id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return runtime.AlertPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return runtime.AlertPage{}, err
		}
		page.Items = append(page.Items, a)
	}
	if err := rows.Err(); err != nil {
		return runtime.AlertPage{}, err
	}
	return page, nil
}

func (s *Store) TriageAlert(ctx context.Context, orgID, alertID string, triage runtime.AlertTriage) (runtime.Alert, error) {
	if !runtime.ValidAlertStatus(triage.Status) {
		return runtime.Alert{}, runtime.ErrInvalidAlertPatch
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return runtime.Alert{}, err
	}
	defer tx.Rollback(ctx)

	var current runtime.AlertStatus
	err = tx.QueryRow(ctx,
		`SELECT status FROM runtime_alerts WHERE organization_id = $1 AND id = $2 FOR UPDATE`,
		orgID, alertID).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return runtime.Alert{}, runtime.ErrNotFound
	}
	if err != nil {
		return runtime.Alert{}, err
	}

	var assignee any
	setAssignee := triage.AssigneeID != nil
	if setAssignee && *triage.AssigneeID != "" {
		// id::text keeps a malformed assignee a validation error instead of a
		// cast error, matching the finding triage contract.
		var authorized bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS(SELECT 1 FROM users WHERE id::text = $1 AND organization_id = $2 AND disabled_at IS NULL)`,
			*triage.AssigneeID, orgID).Scan(&authorized); err != nil {
			return runtime.Alert{}, err
		}
		if !authorized {
			return runtime.Alert{}, runtime.ErrInvalidAlertPatch
		}
		assignee = *triage.AssigneeID
	}

	setComment := triage.Comment != nil
	comment := ""
	if setComment {
		comment = *triage.Comment
	}
	_, err = tx.Exec(ctx, `
UPDATE runtime_alerts SET
  status = $1,
  assignee_id = CASE WHEN $2 THEN $3::text::uuid ELSE assignee_id END,
  triage_comment = CASE WHEN $4 THEN $5 ELSE triage_comment END,
  updated_at = now()
WHERE organization_id = $6 AND id = $7`,
		string(triage.Status), setAssignee, assignee, setComment, comment, orgID, alertID)
	if isUniqueViolation(err) {
		return runtime.Alert{}, runtime.ErrAlertConflict
	}
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return runtime.Alert{}, runtime.ErrNotFound
	}
	if err != nil {
		return runtime.Alert{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return runtime.Alert{}, err
	}
	return s.GetAlert(ctx, orgID, alertID)
}

// isInvalidUUID reports PostgreSQL's invalid-text-representation error (22P02),
// which callers surface as "not found" for path-supplied IDs.
func isInvalidUUID(err error) bool {
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return pgErr.SQLState() == "22P02"
	}
	return false
}

// SyncAlertTriageFromFinding mirrors a human detection-finding triage decision
// onto alerts in the same organization whose scope carries the finding's
// internal runtime_session_id and whose category equals the finding family.
//
// Matching is deliberately narrow. Only alerts projected from findings
// (protection id runtime.ai-context) whose scope carries the finding's internal
// runtime_session_id and whose category equals the finding family are updated;
// alerts without scope.runtime_session_id or with a legacy non-family category
// are never matched through endpoint or native session heuristics. Returns the
// number of updated alerts; 0 with a nil error means nothing was eligible to
// synchronize.
func (s *Store) SyncAlertTriageFromFinding(ctx context.Context, orgID, detectionID, findingStatus string) (int64, error) {
	target, ok := runtime.AlertStatusForFindingTriage(findingStatus)
	if !ok {
		return 0, nil
	}
	var sessionID, family string
	err := s.pool.QueryRow(ctx, `
SELECT session_id::text, family
FROM runtime_detection_findings
WHERE organization_id = $1 AND detection_id = $2`, orgID, detectionID).Scan(&sessionID, &family)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	sessionID = strings.TrimSpace(sessionID)
	family = strings.TrimSpace(family)
	if !looksLikeInternalUUID(sessionID) || !detection.ValidFamily(family) {
		return 0, nil
	}
	query := `
UPDATE runtime_alerts
SET status = $4, updated_at = now()
WHERE organization_id = $1
  AND COALESCE(scope->>'runtime_session_id', '') = $2
  AND category = $3
  AND protection_id = $5`
	if target == runtime.AlertResolved {
		// A human false_positive decision on the alert stays; a confirmed
		// finding must not silently overturn it.
		query += `
  AND status <> 'false_positive'`
	}
	tag, err := s.pool.Exec(ctx, query, orgID, sessionID, family, string(target), aiAlertProtectionID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func stringOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func intOrZero(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func floatOrZero(value *float64) float64 {
	if value == nil {
		return 0
	}
	return *value
}
