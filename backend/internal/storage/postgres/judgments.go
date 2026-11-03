package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

const (
	// highRiskMarkerScore mirrors the console's high-risk threshold. A prior
	// non-shadow judgment at or above it becomes a fixed session-memory key so
	// later adjudication does not lose the earlier conclusion to window trim.
	highRiskMarkerScore = 70
	maxHighRiskEvidence = 12
)

// judgmentExecer is implemented by both pgx.Tx and *pgxpool.Pool. Marker writes
// are derived data: a failure is logged and never blocks the judgment itself.
type judgmentExecer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

const judgmentSelect = `SELECT id, organization_id, COALESCE(alert_id::text, ''), event_id,
       COALESCE(session_id, ''), COALESCE(endpoint_id::text, ''), COALESCE(rule_id, ''),
       COALESCE(control_point, ''), status, COALESCE(verdict, ''), risk_score, confidence,
       categories, evidence, rationale, recommended_action, model_profile, model_name,
       model_revision, prompt_version, context_version, policy_version, context_hash,
       trigger_kind, shadow, cache_hit, input_tokens, output_tokens, latency_ms,
       error_code, created_at, updated_at
FROM runtime_judgments`

// enqueueJudgmentJob writes one outbox row inside the event ingest transaction.
// Only policy-decision events raise alerts, so only those are enqueued here.
// The caller has already read the organization's async switch for the batch.
func enqueueJudgmentJob(ctx context.Context, tx pgx.Tx, orgID string, alert runtime.Alert, e runtime.Event) error {
	if alert.ID == "" || e.NativeEventName != decisionEventName {
		return nil
	}
	eventID := e.EventID
	// The decision event references the original tool/prompt event. Judge the
	// original action, not the AxivowPolicyDecision envelope.
	if len(alert.EvidenceEventIDs) > 1 {
		eventID = alert.EvidenceEventIDs[len(alert.EvidenceEventIDs)-1]
	}
	_, err := tx.Exec(ctx, `
INSERT INTO runtime_judgment_jobs
  (organization_id, alert_id, event_id, session_id, trigger_kind, policy_version, shadow)
VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6, false)
ON CONFLICT DO NOTHING`,
		orgID, alert.ID, eventID, alert.Scope.RuntimeSessionID, string(judgment.TriggerPolicyDecision), alert.PolicyVersion)
	return err
}

// continuousJudgmentEvents lists the prompt, tool-call and tool-result events
// that receive a continuous session judgment. Lifecycle, notification,
// compaction and policy-decision events are deliberately excluded: they add
// context but not a new action to adjudicate.
var continuousJudgmentEvents = map[string]bool{
	// User prompt / intent.
	"UserPromptSubmit": true, "beforeSubmitPrompt": true, "chat.message": true,
	"message_received": true, "llm_input": true, "pre_llm_call": true, "agent/pre-step": true,
	// Tool invocation.
	"PreToolUse": true, "preToolUse": true, "PermissionRequest": true,
	"before_tool_call": true, "pre_tool_call": true,
	"tool.execute.before": true, "tools/pre-execute": true,
	"beforeShellExecution": true, "beforeMCPExecution": true,
	"beforeReadFile": true, "beforeTabFileRead": true,
	// Tool result.
	"PostToolUse": true, "PostToolUseFailure": true,
	"postToolUse": true, "postToolUseFailure": true,
	"after_tool_call": true, "post_tool_call": true,
	"tool.execute.after": true, "afterShellExecution": true,
	"afterMCPExecution": true, "afterFileEdit": true, "afterTabFileEdit": true,
}

// enqueueContinuousJudgmentJob queues a shadow judgment for one ordinary
// session event. It carries no alert id, only the internal session id, so the
// result feeds the session risk view without creating or changing alerts.
func enqueueContinuousJudgmentJob(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event, runtimeSessionID string) error {
	if runtimeSessionID == "" || e.NativeEventName == decisionEventName || !continuousJudgmentEvents[e.NativeEventName] {
		return nil
	}
	_, err := tx.Exec(ctx, `
INSERT INTO runtime_judgment_jobs
  (organization_id, alert_id, event_id, session_id, trigger_kind, policy_version, shadow)
VALUES ($1, NULL, $2, $3, $4, '', true)
ON CONFLICT DO NOTHING`,
		orgID, e.EventID, runtimeSessionID, string(judgment.TriggerSessionEvent))
	return err
}

// judgmentAsyncEnabled reads the organization switch inside the ingest
// transaction. Missing settings mean async adjudication is off.
func judgmentAsyncEnabled(ctx context.Context, tx pgx.Tx, orgID string) (bool, error) {
	var enabled bool
	err := tx.QueryRow(ctx, `
SELECT async_enabled FROM runtime_judgment_settings WHERE organization_id = $1`, orgID).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return enabled, err
}

func (s *Store) Enqueue(ctx context.Context, orgID, alertID, eventID, sessionID string, kind judgment.TriggerKind, policyVersion string, shadow bool) error {
	_, err := s.pool.Exec(ctx, `
INSERT INTO runtime_judgment_jobs
  (organization_id, alert_id, event_id, session_id, trigger_kind, policy_version, shadow)
VALUES ($1, NULLIF($2, '')::uuid, $3, NULLIF($4, ''), $5, $6, $7)
ON CONFLICT DO NOTHING`, orgID, alertID, eventID, sessionID, string(kind), policyVersion, shadow)
	return err
}

func (s *Store) ClaimJob(ctx context.Context) (judgment.Job, error) {
	var job judgment.Job
	err := s.pool.QueryRow(ctx, `
UPDATE runtime_judgment_jobs
SET status = 'running', attempt = attempt + 1, updated_at = now()
WHERE id = (
  SELECT id FROM runtime_judgment_jobs
  WHERE status = 'pending' AND available_at <= now()
  ORDER BY created_at ASC
  FOR UPDATE SKIP LOCKED
  LIMIT 1
)
RETURNING id, organization_id, COALESCE(judgment_id::text, ''), COALESCE(alert_id::text, ''),
          event_id, COALESCE(session_id, ''), trigger_kind, policy_version, attempt, shadow`,
	).Scan(&job.ID, &job.OrganizationID, &job.JudgmentID, &job.AlertID,
		&job.EventID, &job.SessionID, &job.TriggerKind, &job.PolicyVersion, &job.Attempt, &job.Shadow)
	if errors.Is(err, pgx.ErrNoRows) {
		return judgment.Job{}, judgment.ErrNoJob
	}
	return job, err
}

func (s *Store) SaveJudgment(ctx context.Context, job judgment.Job, j judgment.Judgment) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Fence a stale worker: only the attempt that still owns the claimed job
	// may write its result.
	tag, err := tx.Exec(ctx, `
UPDATE runtime_judgment_jobs
SET status = 'succeeded', updated_at = now()
WHERE id = $1 AND attempt = $2 AND status = 'running'`, job.ID, job.Attempt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return tx.Commit(ctx)
	}

	categories, err := json.Marshal(nonNilStrings(j.Categories))
	if err != nil {
		return err
	}
	evidence, err := json.Marshal(nonNilEvidence(j.Evidence))
	if err != nil {
		return err
	}
	var id string
	err = tx.QueryRow(ctx, `
INSERT INTO runtime_judgments
  (organization_id, alert_id, event_id, session_id, endpoint_id, rule_id, control_point,
   status, verdict, risk_score, confidence, categories, evidence, rationale,
   recommended_action, model_profile, model_name, model_revision, prompt_version,
   context_version, policy_version, context_hash, trigger_kind, shadow, cache_hit,
   input_tokens, output_tokens, latency_ms, error_code, created_at, updated_at,
   context_coverage)
VALUES ($1, NULLIF($2, '')::uuid, $3, NULLIF($4, ''), NULLIF($5, '')::uuid, NULLIF($6, ''),
        NULLIF($7, ''), $8, NULLIF($9, ''), $10, $11, $12, $13, $14, $15, $16, $17, $18,
        $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32)
ON CONFLICT DO NOTHING
RETURNING id`,
		j.OrganizationID, j.AlertID, j.EventID, j.SessionID, j.EndpointID, j.RuleID, j.ControlPoint,
		j.Status, string(j.Verdict), j.RiskScore, j.Confidence, categories, evidence, j.Rationale,
		j.RecommendedAction, j.ModelProfile, j.ModelName, j.ModelRevision, j.PromptVersion,
		j.ContextVersion, j.PolicyVersion, j.ContextHash, string(j.TriggerKind), j.Shadow, j.CacheHit,
		j.InputTokens, j.OutputTokens, j.LatencyMS, j.ErrorCode, j.CreatedAt, j.UpdatedAt,
		contextCoverageJSON(j.ContextCoverage)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		existing, getErr := scanJudgment(tx.QueryRow(ctx, judgmentSelect+`
WHERE organization_id = $1 AND event_id = $2
  AND COALESCE(rule_id, '') = COALESCE($3, '')
  AND COALESCE(model_profile, '') = COALESCE($4, '')
  AND COALESCE(prompt_version, '') = COALESCE($5, '')
LIMIT 1`, j.OrganizationID, j.EventID, j.RuleID, j.ModelProfile, j.PromptVersion))
		if getErr != nil {
			return getErr
		}
		id = existing.ID
	}
	if err != nil {
		return err
	}
	if id == "" {
		id = j.ID
	}
	s.upsertHighRiskMarker(ctx, tx, j)
	if _, err := tx.Exec(ctx, `UPDATE runtime_judgment_jobs SET judgment_id = $2 WHERE id = $1`, job.ID, nullableText(id)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SaveDirect persists a synchronous judgment without an outbox row. It uses
// the same unique key as the worker, so a later async retry joins the same
// result instead of duplicating it.
func (s *Store) SaveDirect(ctx context.Context, j judgment.Judgment) (judgment.Judgment, error) {
	categories, err := json.Marshal(nonNilStrings(j.Categories))
	if err != nil {
		return judgment.Judgment{}, err
	}
	evidence, err := json.Marshal(nonNilEvidence(j.Evidence))
	if err != nil {
		return judgment.Judgment{}, err
	}
	var id string
	err = s.pool.QueryRow(ctx, `
INSERT INTO runtime_judgments
  (organization_id, alert_id, event_id, session_id, endpoint_id, rule_id, control_point,
   status, verdict, risk_score, confidence, categories, evidence, rationale,
   recommended_action, model_profile, model_name, model_revision, prompt_version,
   context_version, policy_version, context_hash, trigger_kind, shadow, cache_hit,
   input_tokens, output_tokens, latency_ms, error_code, created_at, updated_at,
   context_coverage)
VALUES ($1, NULLIF($2, '')::uuid, $3, NULLIF($4, ''), NULLIF($5, '')::uuid, NULLIF($6, ''),
        NULLIF($7, ''), $8, NULLIF($9, ''), $10, $11, $12, $13, $14, $15, $16, $17, $18,
        $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32)
ON CONFLICT DO NOTHING
RETURNING id`,
		j.OrganizationID, j.AlertID, j.EventID, j.SessionID, j.EndpointID, j.RuleID, j.ControlPoint,
		j.Status, string(j.Verdict), j.RiskScore, j.Confidence, categories, evidence, j.Rationale,
		j.RecommendedAction, j.ModelProfile, j.ModelName, j.ModelRevision, j.PromptVersion,
		j.ContextVersion, j.PolicyVersion, j.ContextHash, string(j.TriggerKind), j.Shadow, j.CacheHit,
		j.InputTokens, j.OutputTokens, j.LatencyMS, j.ErrorCode, j.CreatedAt, j.UpdatedAt,
		contextCoverageJSON(j.ContextCoverage)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		existing, getErr := scanJudgment(s.pool.QueryRow(ctx, judgmentSelect+`
WHERE organization_id = $1 AND event_id = $2
  AND COALESCE(rule_id, '') = COALESCE($3, '')
  AND COALESCE(model_profile, '') = COALESCE($4, '')
  AND COALESCE(prompt_version, '') = COALESCE($5, '')
LIMIT 1`, j.OrganizationID, j.EventID, j.RuleID, j.ModelProfile, j.PromptVersion))
		if getErr != nil {
			return judgment.Judgment{}, getErr
		}
		return existing, nil
	}
	if err != nil {
		return judgment.Judgment{}, err
	}
	j.ID = id
	s.upsertHighRiskMarker(ctx, s.pool, j)
	return j, nil
}

func (s *Store) FailJob(ctx context.Context, job judgment.Job, code string) error {
	_, err := s.pool.Exec(ctx, `
UPDATE runtime_judgment_jobs
SET status = 'failed', updated_at = now()
WHERE id = $1 AND attempt = $2 AND status = 'running'`, job.ID, job.Attempt)
	return err
}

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
// alert's native session id and rule id. An empty ruleID matches any rule in
// that session, mirroring alerts without a rule.
func (s *Store) ListForAlert(ctx context.Context, orgID, alertID, sessionID, ruleID string, limit int) ([]judgment.Judgment, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, judgmentSelect+`
WHERE organization_id = $1
  AND (alert_id = $2
       OR ($3 <> '' AND alert_id IS NULL AND session_id = $3
           AND ($4 = '' OR COALESCE(rule_id, '') = $4)))
ORDER BY created_at DESC
LIMIT $5`, orgID, alertID, sessionID, ruleID, limit)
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
	var categories, evidence []byte
	var status, verdict, triggerKind string
	if err := row.Scan(
		&j.ID, &j.OrganizationID, &j.AlertID, &j.EventID, &j.SessionID, &j.EndpointID,
		&j.RuleID, &j.ControlPoint, &status, &verdict, &j.RiskScore, &j.Confidence,
		&categories, &evidence, &j.Rationale, &j.RecommendedAction, &j.ModelProfile,
		&j.ModelName, &j.ModelRevision, &j.PromptVersion, &j.ContextVersion,
		&j.PolicyVersion, &j.ContextHash, &triggerKind, &j.Shadow, &j.CacheHit,
		&j.InputTokens, &j.OutputTokens, &j.LatencyMS, &j.ErrorCode, &j.CreatedAt, &j.UpdatedAt,
	); err != nil {
		return judgment.Judgment{}, err
	}
	j.Status = judgment.Status(status)
	j.Verdict = judgment.Verdict(verdict)
	j.TriggerKind = judgment.TriggerKind(triggerKind)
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

// contextCoverageJSON keeps the persisted coverage bounded and well-formed.
// The column is NOT NULL DEFAULT '{}', so a missing or invalid payload is
// stored as an empty object instead of failing the judgment write.
func contextCoverageJSON(value json.RawMessage) json.RawMessage {
	if len(value) == 0 || !json.Valid(value) {
		return json.RawMessage("{}")
	}
	return value
}

// upsertHighRiskMarker records a prior high-risk judgment as a fixed session
// memory key. Only the score, verdict and evidence IDs are stored; the model
// rationale is deliberately not copied into memory.
func (s *Store) upsertHighRiskMarker(ctx context.Context, db judgmentExecer, j judgment.Judgment) {
	if j.Shadow || j.RiskScore < highRiskMarkerScore || j.SessionID == "" || j.EventID == "" {
		return
	}
	evidence := make([]string, 0, len(j.Evidence))
	for _, item := range j.Evidence {
		if item.EventID == "" {
			continue
		}
		evidence = append(evidence, item.EventID)
		if len(evidence) == maxHighRiskEvidence {
			break
		}
	}
	if len(evidence) == 0 {
		evidence = []string{j.EventID}
	}
	rawEvidence, err := json.Marshal(evidence)
	if err != nil {
		return
	}
	excerpt := fmt.Sprintf("risk_score=%d verdict=%s", j.RiskScore, j.Verdict)
	if _, err := db.Exec(ctx, `
INSERT INTO runtime_session_memory_keys
  (organization_id, session_id, event_id, kind, severity, source, excerpt,
   evidence_event_ids, observed_at, sequence)
SELECT $1, s.id, $3, 'high_risk', 'high', 'judgment', $4, $5::jsonb, $6, 0
FROM agent_sessions s
WHERE s.organization_id = $1 AND s.id::text = $2
ON CONFLICT DO NOTHING`,
		j.OrganizationID, j.SessionID, j.EventID, excerpt, rawEvidence, j.CreatedAt); err != nil {
		slog.Warn("写入高风险会话记忆标记失败",
			"event_id", j.EventID, "error", err)
	}
}
