package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// detectionFindingColumns is shared by every finding query so the scan order
// stays in sync with scanDetectionFinding. Experiment attribution is appended
// last; older rows read as empty strings (= outside any experiment).
const detectionFindingColumns = `detection_id, organization_id, session_id, family, verdict, status, severity, confidence,
  risk_score, detection_name, summary, rationale, dedup_key, evidence, missing_context,
  coverage, state_version, model_profile, model_name, prompt_version, context_version,
  version, first_seen, last_seen, created_at, updated_at, experiment_id, arm`

// SaveSessionGraph replaces the reconstructible fact/edge cache for one
// session. Raw runtime_events remain the authority; this cache can be rebuilt
// at any time and never becomes evidence on its own.
func (s *Store) SaveSessionGraph(ctx context.Context, orgID, sessionID string, facts []detection.Fact, graph detection.Graph) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM runtime_detection_edges WHERE organization_id=$1 AND session_id=$2`, orgID, sessionID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM runtime_detection_facts WHERE organization_id=$1 AND session_id=$2`, orgID, sessionID); err != nil {
		return err
	}
	for _, fact := range facts {
		raw, err := json.Marshal(fact)
		if err != nil {
			return err
		}
		coverage, err := json.Marshal(fact.Coverage)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO runtime_detection_facts
  (organization_id, session_id, fact_id, raw_event_id, kind, actor, integrity, observed_at, fact, coverage)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
ON CONFLICT (organization_id, session_id, fact_id) DO UPDATE
SET raw_event_id=EXCLUDED.raw_event_id, kind=EXCLUDED.kind, actor=EXCLUDED.actor,
    integrity=EXCLUDED.integrity, observed_at=EXCLUDED.observed_at, fact=EXCLUDED.fact, coverage=EXCLUDED.coverage`,
			orgID, sessionID, fact.ID, fact.RawEventID, string(fact.Kind), string(fact.Actor),
			string(fact.Integrity), fact.ObservedAt, raw, coverage); err != nil {
			return err
		}
	}
	for _, edge := range graph.Edges {
		edgeKey := edgeHash(edge.From, edge.To, string(edge.Kind))
		if _, err := tx.Exec(ctx, `
INSERT INTO runtime_detection_edges
  (organization_id, session_id, edge_key, from_fact_id, to_fact_id, kind, integrity, evidence_event_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT (organization_id, session_id, edge_key) DO UPDATE
SET from_fact_id=EXCLUDED.from_fact_id, to_fact_id=EXCLUDED.to_fact_id,
    kind=EXCLUDED.kind, integrity=EXCLUDED.integrity, evidence_event_id=EXCLUDED.evidence_event_id`,
			orgID, sessionID, edgeKey, edge.From, edge.To, string(edge.Kind), string(edge.Integrity), edge.EvidenceEventID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// SaveSemanticState stores the reconstructible semantic state cache.
func (s *Store) SaveSemanticState(ctx context.Context, orgID, sessionID string, state detection.SemanticState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
INSERT INTO runtime_detection_state (organization_id, session_id, state_version, state, updated_at)
VALUES ($1,$2,$3,$4,now())
ON CONFLICT (organization_id, session_id) DO UPDATE
SET state_version=EXCLUDED.state_version, state=EXCLUDED.state, updated_at=now()`,
		orgID, sessionID, state.Version, raw)
	return err
}

// SessionDetectionState returns the last persisted semantic state.
func (s *Store) SessionDetectionState(ctx context.Context, orgID, sessionID string) (detection.SemanticState, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT state FROM runtime_detection_state WHERE organization_id=$1 AND session_id=$2`, orgID, sessionID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return detection.SemanticState{}, detection.ErrStateNotFound
	}
	if err != nil {
		return detection.SemanticState{}, err
	}
	var state detection.SemanticState
	if err := json.Unmarshal(raw, &state); err != nil {
		return detection.SemanticState{}, err
	}
	return state, nil
}

// UpsertFinding persists the fused finding. First-seen identity is preserved;
// human triage state is never overwritten by an automated pass.
func (s *Store) UpsertFinding(ctx context.Context, finding detection.Finding) (detection.Finding, error) {
	evidence, err := json.Marshal(finding.Evidence)
	if err != nil {
		return detection.Finding{}, err
	}
	missing, err := json.Marshal(finding.MissingContext)
	if err != nil {
		return detection.Finding{}, err
	}
	coverage, err := json.Marshal(finding.Coverage)
	if err != nil {
		return detection.Finding{}, err
	}
	row := s.pool.QueryRow(ctx, `
INSERT INTO runtime_detection_findings
  (detection_id, organization_id, session_id, family, verdict, status, severity, confidence,
   risk_score, detection_name, summary, rationale, dedup_key, evidence, missing_context,
   coverage, state_version, model_profile, model_name, prompt_version, context_version,
   version, first_seen, last_seen, experiment_id, arm, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,now(),now())
ON CONFLICT (organization_id, detection_id) DO UPDATE SET
  -- A human triage decision is authoritative. Once confirmed or marked
  -- false_positive, an automated pass must not rewrite the classification
  -- columns into a contradictory row (for example status=false_positive with
  -- verdict=malicious); it only advances first/last-seen evidence.
  verdict=CASE WHEN runtime_detection_findings.status IN ('confirmed','false_positive')
               THEN runtime_detection_findings.verdict ELSE EXCLUDED.verdict END,
  status=CASE WHEN runtime_detection_findings.status IN ('confirmed','false_positive')
              THEN runtime_detection_findings.status ELSE EXCLUDED.status END,
  severity=CASE WHEN runtime_detection_findings.status IN ('confirmed','false_positive')
                THEN runtime_detection_findings.severity ELSE EXCLUDED.severity END,
  confidence=CASE WHEN runtime_detection_findings.status IN ('confirmed','false_positive')
                  THEN runtime_detection_findings.confidence ELSE EXCLUDED.confidence END,
  risk_score=CASE WHEN runtime_detection_findings.status IN ('confirmed','false_positive')
                  THEN runtime_detection_findings.risk_score ELSE EXCLUDED.risk_score END,
  detection_name=CASE
    WHEN runtime_detection_findings.detection_name='' THEN EXCLUDED.detection_name
    WHEN EXCLUDED.verdict IN ('malicious','suspicious')
         AND runtime_detection_findings.verdict NOT IN ('malicious','suspicious')
      THEN EXCLUDED.detection_name
    ELSE runtime_detection_findings.detection_name END,
  summary=EXCLUDED.summary, rationale=EXCLUDED.rationale,
  evidence=EXCLUDED.evidence, missing_context=EXCLUDED.missing_context, coverage=EXCLUDED.coverage,
  state_version=EXCLUDED.state_version, model_profile=EXCLUDED.model_profile,
  model_name=EXCLUDED.model_name, prompt_version=EXCLUDED.prompt_version,
  context_version=EXCLUDED.context_version, version=EXCLUDED.version,
  -- First attribution wins: a finding produced outside an experiment is never
  -- relabeled, and an experiment finding keeps its original arm after rollback.
  experiment_id=CASE WHEN runtime_detection_findings.experiment_id=''
                     THEN EXCLUDED.experiment_id ELSE runtime_detection_findings.experiment_id END,
  arm=CASE WHEN runtime_detection_findings.arm=''
           THEN EXCLUDED.arm ELSE runtime_detection_findings.arm END,
  last_seen=EXCLUDED.last_seen, updated_at=now()
RETURNING `+detectionFindingColumns,
		finding.DetectionID, finding.OrganizationID, finding.SessionID, string(finding.Family),
		string(finding.Verdict), string(finding.Status), finding.Severity, finding.Confidence,
		finding.RiskScore, finding.DetectionName, finding.Summary, finding.Rationale, finding.DedupKey,
		evidence, missing, coverage, finding.StateVersion, finding.ModelProfile, finding.ModelName,
		finding.PromptVersion, finding.ContextVersion, finding.Version, finding.FirstSeen, finding.LastSeen,
		finding.ExperimentID, finding.Arm)
	return scanDetectionFinding(row)
}

// SessionFindings lists findings for one session, highest risk first.
func (s *Store) SessionFindings(ctx context.Context, orgID, sessionID string) ([]detection.Finding, error) {
	rows, err := s.pool.Query(ctx, `
SELECT `+detectionFindingColumns+`
FROM runtime_detection_findings
WHERE organization_id=$1 AND session_id=$2
ORDER BY risk_score DESC, last_seen DESC`, orgID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDetectionFindings(rows)
}

// ListDetectionFindings is the org-scoped, filterable list used by the
// console. Query is matched case-insensitively against detection name,
// summary, family code and family display label. The stable detection_id
// tie-break keeps offset paging deterministic.
func (s *Store) ListDetectionFindings(ctx context.Context, orgID string, filter detection.FindingFilter) (detection.FindingPage, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	where := ` WHERE organization_id = $1
  AND ($2 = '' OR session_id = NULLIF($2, '')::uuid)
  AND ($3 = '' OR family = $3)
  AND ($4 = '' OR verdict = $4)
  AND ($5 = '' OR status = $5)
  AND ($6 = '' OR coverage->>'state' = $6)`
	args := []any{orgID, filter.SessionID, filter.Family, filter.Verdict, filter.Status, filter.CoverageState}
	if filter.Query != "" {
		args = append(args, "%"+filter.Query+"%")
		pattern := fmt.Sprintf("$%d", len(args))
		args = append(args, familiesMatchingLabel(filter.Query))
		where += fmt.Sprintf(` AND (detection_name ILIKE %s OR summary ILIKE %s OR family ILIKE %s OR family = ANY($%d::text[]))`,
			pattern, pattern, pattern, len(args))
	}

	args = append(args, limit+1, offset)
	rows, err := s.pool.Query(ctx, `SELECT `+detectionFindingColumns+`
FROM runtime_detection_findings`+where+
		fmt.Sprintf(` ORDER BY risk_score DESC, last_seen DESC, detection_id ASC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return detection.FindingPage{}, err
	}
	defer rows.Close()
	items, err := scanDetectionFindings(rows)
	if err != nil {
		return detection.FindingPage{}, err
	}
	page := detection.FindingPage{Limit: limit, Offset: offset, Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.HasMore = true
	}
	return page, nil
}

// familiesMatchingLabel returns family codes whose display label contains the
// query, so callers can search by the labels the console renders instead of
// only the internal family codes.
func familiesMatchingLabel(query string) []string {
	lower := strings.ToLower(query)
	matches := make([]string, 0, len(detection.Families))
	for _, family := range detection.Families {
		if strings.Contains(strings.ToLower(detection.FamilyLabel(family)), lower) {
			matches = append(matches, string(family))
		}
	}
	return matches
}

// ListDetectionFindingsFiltered is the org-scoped list used by experiment and
// product comparisons. AgentProduct is matched through the owning session so a
// product-neutral finding row never needs a product column of its own.
func (s *Store) ListDetectionFindingsFiltered(ctx context.Context, orgID string, filter detection.FindingFilter) ([]detection.Finding, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
SELECT f.detection_id, f.organization_id, f.session_id, f.family, f.verdict, f.status, f.severity,
  f.confidence, f.risk_score, f.detection_name, f.summary, f.rationale, f.dedup_key, f.evidence,
  f.missing_context, f.coverage, f.state_version, f.model_profile, f.model_name, f.prompt_version,
  f.context_version, f.version, f.first_seen, f.last_seen, f.created_at, f.updated_at,
  f.experiment_id, f.arm
FROM runtime_detection_findings f
WHERE f.organization_id = $1
  AND ($2 = '' OR f.session_id = NULLIF($2, '')::uuid)
  AND ($3 = '' OR f.family = $3)
  AND ($4 = '' OR f.status = $4)
  AND ($5 = '' OR f.experiment_id = $5)
  AND ($6 = '' OR f.arm = $6)
  AND ($7 = '' OR EXISTS (
        SELECT 1 FROM agent_sessions s
        WHERE s.organization_id = f.organization_id
          AND s.id = f.session_id
          AND s.agent_product = $7))
ORDER BY f.experiment_id ASC, f.arm ASC, f.risk_score DESC, f.last_seen DESC
LIMIT $8`, orgID, filter.SessionID, filter.Family, filter.Status,
		filter.ExperimentID, filter.Arm, filter.AgentProduct, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDetectionFindings(rows)
}

// GetDetectionFinding returns one finding within the organization.
func (s *Store) GetDetectionFinding(ctx context.Context, orgID, detectionID string) (detection.Finding, error) {
	row := s.pool.QueryRow(ctx, `
SELECT `+detectionFindingColumns+`
FROM runtime_detection_findings WHERE organization_id=$1 AND detection_id=$2`, orgID, detectionID)
	finding, err := scanDetectionFinding(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return detection.Finding{}, detection.ErrFindingNotFound
	}
	return finding, err
}

// UpdateFindingTriage is an explicit human decision. Automated passes skip a
// confirmed/false-positive finding on the next upsert.
func (s *Store) UpdateFindingTriage(ctx context.Context, orgID, detectionID, status string) (detection.Finding, error) {
	tag, err := s.pool.Exec(ctx, `
UPDATE runtime_detection_findings SET status=$3, updated_at=now()
WHERE organization_id=$1 AND detection_id=$2`, orgID, detectionID, status)
	if err != nil {
		return detection.Finding{}, err
	}
	if tag.RowsAffected() == 0 {
		return detection.Finding{}, detection.ErrFindingNotFound
	}
	return s.GetDetectionFinding(ctx, orgID, detectionID)
}

// SyncFindingTriageFromAlert mirrors a human alert triage decision onto the
// detection findings in the same organization that share the alert's internal
// runtime session and risk family.
//
// The alert category is the risk family for AI alerts: upsertAIAlert derives it
// from judgment.Categories, which findingCategories builds from non-benign
// finding families. Only alerts projected from findings (protection id
// runtime.ai-context) are eligible; a legacy rule alert whose category happens
// to equal a family name is not. Alerts without an internal
// scope.runtime_session_id, without a category, or with a non-family category
// are not synchronized: matching is never widened to the endpoint, native
// session or whole organization.
//
// Returns the number of updated findings; 0 with a nil error means nothing was
// eligible to synchronize (so callers must not claim a sync happened).
func (s *Store) SyncFindingTriageFromAlert(ctx context.Context, orgID, alertID string, status runtime.AlertStatus) (int64, error) {
	target, overwriteHuman, ok := runtime.FindingStatusForAlertTriage(status)
	if !ok {
		return 0, nil
	}
	var sessionID, category string
	err := s.pool.QueryRow(ctx, `
SELECT COALESCE(scope->>'runtime_session_id', ''), category
FROM runtime_alerts
WHERE organization_id = $1 AND id = $2 AND protection_id = $3`,
		orgID, alertID, aiAlertProtectionID).Scan(&sessionID, &category)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	sessionID = strings.TrimSpace(sessionID)
	category = strings.TrimSpace(category)
	if !looksLikeInternalUUID(sessionID) || !detection.ValidFamily(category) {
		return 0, nil
	}
	query := `
UPDATE runtime_detection_findings
SET status = $4, updated_at = now()
WHERE organization_id = $1 AND session_id = $2 AND family = $3`
	if !overwriteHuman {
		// Only findings without a human conclusion are raised to confirmed.
		// A prior false_positive or confirmed decision is left untouched.
		query += `
  AND status IN ('open', 'needs_review', 'insufficient_context', 'conflict')`
	}
	tag, err := s.pool.Exec(ctx, query, orgID, sessionID, category, target)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

type detectionScanner interface {
	Scan(dest ...any) error
}

func scanDetectionFinding(row detectionScanner) (detection.Finding, error) {
	var finding detection.Finding
	var family, verdict, status string
	var evidence, missing, coverage []byte
	var createdAt, firstSeen, lastSeen, updatedAt time.Time
	if err := row.Scan(&finding.DetectionID, &finding.OrganizationID, &finding.SessionID,
		&family, &verdict, &status, &finding.Severity, &finding.Confidence, &finding.RiskScore,
		&finding.DetectionName, &finding.Summary, &finding.Rationale, &finding.DedupKey,
		&evidence, &missing, &coverage, &finding.StateVersion, &finding.ModelProfile,
		&finding.ModelName, &finding.PromptVersion, &finding.ContextVersion, &finding.Version,
		&firstSeen, &lastSeen, &createdAt, &updatedAt, &finding.ExperimentID, &finding.Arm); err != nil {
		return detection.Finding{}, err
	}
	finding.Family = detection.Family(family)
	finding.Verdict = detection.FindingVerdict(verdict)
	finding.Status = detection.FindingStatus(status)
	finding.FirstSeen, finding.LastSeen = firstSeen, lastSeen
	finding.CreatedAt, finding.UpdatedAt = createdAt, updatedAt
	if err := json.Unmarshal(evidence, &finding.Evidence); err != nil {
		return detection.Finding{}, err
	}
	if err := json.Unmarshal(missing, &finding.MissingContext); err != nil {
		return detection.Finding{}, err
	}
	if err := json.Unmarshal(coverage, &finding.Coverage); err != nil {
		return detection.Finding{}, err
	}
	return finding, nil
}

func scanDetectionFindings(rows pgx.Rows) ([]detection.Finding, error) {
	out := []detection.Finding{}
	for rows.Next() {
		finding, err := scanDetectionFinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, finding)
	}
	return out, rows.Err()
}

func edgeHash(from, to, kind string) string {
	sum := sha256.Sum256([]byte(from + "\x00" + to + "\x00" + kind))
	return hex.EncodeToString(sum[:16])
}

// ListFeedbackCandidates returns human-triaged findings for corpus feedback.
// It is org-scoped and contains only evidence quotes already stored on the
// finding; no raw event payloads are added.
func (s *Store) ListFeedbackCandidates(ctx context.Context, orgID string, limit int) ([]detection.Finding, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
SELECT `+detectionFindingColumns+`
FROM runtime_detection_findings
WHERE organization_id = $1 AND status IN ('confirmed','false_positive')
ORDER BY updated_at DESC LIMIT $2`, orgID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDetectionFindings(rows)
}
