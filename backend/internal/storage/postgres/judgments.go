package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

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
       error_code, created_at, updated_at, COALESCE(context_coverage, '{}'::jsonb),
       COALESCE(model_missing_context, '[]'::jsonb), COALESCE(detection_name, ''),
       experiment_id, arm
FROM runtime_judgments`

// continuousJudgmentEvents lists the prompt, tool-call and tool-result events
// that receive a continuous session judgment. Lifecycle, notification,
// compaction and policy-decision events are deliberately excluded: they add
// context but not a new action to adjudicate.
// deepJudgmentEvents trigger a deep pass at session end. Stop/SessionEnd carry
// no new action but are the right point to analyze the full chain.
var deepJudgmentEvents = map[string]bool{
	"SessionEnd": true, "session_end": true,
}

var continuousJudgmentEvents = map[string]bool{
	// User prompt / intent.
	"UserPromptSubmit": true, "beforeSubmitPrompt": true, "chat.message": true,
	"message_received": true, "llm_input": true, "pre_llm_call": true, "agent/pre-step": true,
	// DeepSeek Harness native events. user/message 由共享来源规则区分真实用户与
	// Skill 来源；tool/call 与 tools/pre-execute 属于同一次调用的执行前阶段。
	"user/message": true, "tool/call": true, "tool/result": true,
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

// prePhaseDelay 是 tool/call 降级入口的延迟：给迟到的 tools/pre-execute 一个
// 关联机会，避免同一调用被判两次。
const prePhaseDelay = 2 * time.Second

// prePhaseEvent reports whether an event is a pre-execution entry for the same
// tool invocation. tools/pre-execute is the primary entry; tool/call observes
// the same call and only acts as a degraded trigger.
func prePhaseEvent(name string) (primary bool, ok bool) {
	switch name {
	case "tools/pre-execute":
		return true, true
	case "tool/call":
		return false, true
	}
	return false, false
}

// actionKeyFor computes the stage key shared by the pre-execute and tool/call
// entries of one invocation. It binds organization (index column), installation,
// product instance, session, native run id and native call id. When any of those
// is missing the key is empty: no text- or time-based merging is attempted and
// the caller falls back to event-id idempotency.
func actionKeyFor(e runtime.Event, runtimeSessionID string) (string, bool) {
	callID := strings.TrimSpace(e.NativeToolID)
	if callID == "" {
		callID = firstNormalizedString(e.NormalizedJSON, "tool_call_id", "tool_use_id", "call_id")
	}
	parts := []string{
		strings.TrimSpace(e.InstallationID),
		strings.TrimSpace(e.AgentProduct),
		strings.TrimSpace(e.AgentInstanceID),
		strings.TrimSpace(runtimeSessionID),
		strings.TrimSpace(e.SessionRunID),
		callID,
	}
	for _, part := range parts {
		if part == "" {
			return "", false
		}
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return "dsh-pre:" + hex.EncodeToString(sum[:16]), true
}

// enqueueContinuousJudgmentJob queues a shadow judgment for one ordinary
// session event. It carries no alert id, only the internal session id, so the
// result feeds the session risk view without creating or changing alerts.
//
// DeepSeek Harness pre-execution entries share one stage key per invocation:
// tools/pre-execute enqueues immediately, tool/call enqueues two seconds later,
// and whichever arrives second only advances the existing job (never a second
// job). The original event stays the job anchor and its facts are authoritative;
// a later pre-execute cannot pretend the synchronous check already ran. The
// result stage (tool/result) keeps event-id idempotency.
func enqueueContinuousJudgmentJob(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event, runtimeSessionID string) error {
	if runtimeSessionID == "" || e.NativeEventName == decisionEventName || !continuousJudgmentEvents[e.NativeEventName] {
		return nil
	}
	if primary, prePhase := prePhaseEvent(e.NativeEventName); prePhase && strings.EqualFold(e.AgentProduct, "deepseek-harness") {
		actionKey, ok := actionKeyFor(e, runtimeSessionID)
		if !ok {
			// 身份不足：不按文本或时间相近合并，也不承诺该情况下无重复调用。
			if !primary {
				slog.Warn("judgment job missing call identity; falling back to event id idempotency",
					"organization", orgID, "event", e.EventID, "product", e.AgentProduct)
			}
		} else {
			delay := 0 * time.Second
			if !primary {
				delay = prePhaseDelay
			}
			_, err := tx.Exec(ctx, `
INSERT INTO runtime_judgment_jobs
  (organization_id, alert_id, event_id, session_id, trigger_kind, policy_version, shadow, action_key, available_at)
VALUES ($1, NULL, $2, $3, $4, '', true, $5, now() + make_interval(secs => $6))
ON CONFLICT (organization_id, action_key) WHERE action_key IS NOT NULL
DO UPDATE SET available_at = LEAST(runtime_judgment_jobs.available_at, EXCLUDED.available_at),
              updated_at = now()`,
				orgID, e.EventID, runtimeSessionID, string(judgment.TriggerSessionEvent), actionKey, delay.Seconds())
			return err
		}
	}
	_, err := tx.Exec(ctx, `
INSERT INTO runtime_judgment_jobs
  (organization_id, alert_id, event_id, session_id, trigger_kind, policy_version, shadow)
VALUES ($1, NULL, $2, $3, $4, '', true)
ON CONFLICT DO NOTHING`,
		orgID, e.EventID, runtimeSessionID, string(judgment.TriggerSessionEvent))
	return err
}

// firstNormalizedString reads one identifier from the ingested normalized
// fields. It is used only for identity (never for content) and never causes a
// merge when absent.
func firstNormalizedString(raw []byte, keys ...string) string {
	if len(raw) == 0 {
		return ""
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return ""
	}
	for _, key := range keys {
		if text, ok := fields[key].(string); ok && strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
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

// SessionJudgmentTokens reports tokens already spent on one session. It is the
// input to the per-session semantic detection budget.
func (s *Store) SessionJudgmentTokens(ctx context.Context, orgID, sessionID string) (int, error) {
	var total int
	err := s.pool.QueryRow(ctx, `
SELECT COALESCE(SUM(input_tokens + output_tokens), 0)::int
FROM runtime_judgments
WHERE organization_id = $1 AND session_id::text = $2`, orgID, sessionID).Scan(&total)
	return total, err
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
   context_coverage, model_missing_context, detection_name, experiment_id, arm)
VALUES ($1, NULLIF($2, '')::uuid, $3, NULLIF($4, ''), NULLIF($5, '')::uuid, NULLIF($6, ''),
        NULLIF($7, ''), $8, NULLIF($9, ''), $10, $11, $12, $13, $14, $15, $16, $17, $18,
        $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36)
ON CONFLICT DO NOTHING
RETURNING id`,
		j.OrganizationID, j.AlertID, j.EventID, j.SessionID, j.EndpointID, j.RuleID, j.ControlPoint,
		j.Status, string(j.Verdict), j.RiskScore, j.Confidence, categories, evidence, j.Rationale,
		j.RecommendedAction, j.ModelProfile, j.ModelName, j.ModelRevision, j.PromptVersion,
		j.ContextVersion, j.PolicyVersion, j.ContextHash, string(j.TriggerKind), j.Shadow, j.CacheHit,
		j.InputTokens, j.OutputTokens, j.LatencyMS, j.ErrorCode, j.CreatedAt, j.UpdatedAt,
		contextCoverageJSON(j.ContextCoverage), missingContextJSON(j.MissingContext), j.DetectionName,
		j.ExperimentID, j.Arm).Scan(&id)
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
		err = nil
	}
	if err != nil {
		return err
	}
	if id == "" {
		id = j.ID
	}
	j.ID = id
	// The session read model keeps the highest malicious/suspicious score in
	// the same transaction so list/detail pages never re-aggregate judgments.
	updateSessionRiskScoreTx(ctx, tx, j)
	if alertID, alertErr := s.upsertAIAlert(ctx, tx, j); alertErr != nil {
		return alertErr
	} else if alertID != "" {
		if _, err := tx.Exec(ctx, `UPDATE runtime_judgments SET alert_id = $2 WHERE id = $1`, id, alertID); err != nil {
			return err
		}
	}
	s.upsertHighRiskMarkerTx(ctx, tx, j)
	if _, err := tx.Exec(ctx, `UPDATE runtime_judgment_jobs SET judgment_id = $2 WHERE id = $1`, job.ID, nullableText(id)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SaveDirect persists a synchronous judgment without an outbox row. It uses
// the same unique key as the worker, so a later async retry joins the same
// result instead of duplicating it.
func (s *Store) SaveDirect(ctx context.Context, j judgment.Judgment) (judgment.Judgment, error) {
	// A synchronous caller may still carry the product-native session. Persist
	// the internal agent_sessions id when it resolves deterministically; keep
	// the original value otherwise so no cross-tenant association is invented.
	if sessionID, err := s.canonicalJudgmentSession(ctx, s.pool, j.OrganizationID, j.SessionID, j.EndpointID); err != nil {
		return judgment.Judgment{}, err
	} else if sessionID != "" {
		j.SessionID = sessionID
	}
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
   context_coverage, model_missing_context, detection_name, experiment_id, arm)
VALUES ($1, NULLIF($2, '')::uuid, $3, NULLIF($4, ''), NULLIF($5, '')::uuid, NULLIF($6, ''),
        NULLIF($7, ''), $8, NULLIF($9, ''), $10, $11, $12, $13, $14, $15, $16, $17, $18,
        $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36)
ON CONFLICT DO NOTHING
RETURNING id`,
		j.OrganizationID, j.AlertID, j.EventID, j.SessionID, j.EndpointID, j.RuleID, j.ControlPoint,
		j.Status, string(j.Verdict), j.RiskScore, j.Confidence, categories, evidence, j.Rationale,
		j.RecommendedAction, j.ModelProfile, j.ModelName, j.ModelRevision, j.PromptVersion,
		j.ContextVersion, j.PolicyVersion, j.ContextHash, string(j.TriggerKind), j.Shadow, j.CacheHit,
		j.InputTokens, j.OutputTokens, j.LatencyMS, j.ErrorCode, j.CreatedAt, j.UpdatedAt,
		contextCoverageJSON(j.ContextCoverage), missingContextJSON(j.MissingContext), j.DetectionName,
		j.ExperimentID, j.Arm).Scan(&id)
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
		// Rows written before the native-session fix can carry an empty alert
		// id. Heal them once so a repeated synchronous judgment still returns
		// the alert id to the Agent; after that the alert id is non-empty and
		// this path does not upsert again.
		if existing.AlertID == "" {
			if healed, healErr := s.healDirectJudgmentAlert(ctx, existing); healErr != nil {
				return judgment.Judgment{}, healErr
			} else {
				existing = healed
			}
		}
		if err := s.upsertHighRiskMarker(ctx, s.pool, j); err != nil {
			slog.Warn("写入高风险会话记忆标记失败", "event_id", j.EventID, "error", err)
		}
		return existing, nil
	}
	if err != nil {
		return judgment.Judgment{}, err
	}
	j.ID = id
	// Synchronous saves run on the pool, but the risk projection is still
	// derived data: a failure is logged rather than turning a saved judgment
	// into an error. The write is monotonic, so retries are harmless.
	if err := updateSessionRiskScore(ctx, s.pool, j.OrganizationID, j.SessionID, j.Verdict, j.RiskScore); err != nil {
		slog.Warn("更新会话风险分失败", "event_id", j.EventID, "error", err)
	}
	if alertID, alertErr := s.upsertAIAlert(ctx, s.pool, j); alertErr != nil {
		return judgment.Judgment{}, alertErr
	} else if alertID != "" {
		if _, err := s.pool.Exec(ctx, `UPDATE runtime_judgments SET alert_id = $2 WHERE id = $1`, id, alertID); err != nil {
			return judgment.Judgment{}, err
		}
		j.AlertID = alertID
	}
	if err := s.upsertHighRiskMarker(ctx, s.pool, j); err != nil {
		slog.Warn("写入高风险会话记忆标记失败", "event_id", j.EventID, "error", err)
	}
	return j, nil
}

// healDirectJudgmentAlert attaches the matching AI alert to a judgment row
// that already exists without one. It is used only on the idempotent conflict
// path: the first save already created the alert, and later repeats must return
// the same alert id instead of leaving the Agent without an execution target.
func (s *Store) healDirectJudgmentAlert(ctx context.Context, j judgment.Judgment) (judgment.Judgment, error) {
	alertID, err := s.upsertAIAlert(ctx, s.pool, j)
	if err != nil {
		return judgment.Judgment{}, err
	}
	if alertID == "" {
		return j, nil
	}
	if _, err := s.pool.Exec(ctx, `UPDATE runtime_judgments SET alert_id = $2 WHERE id = $1`, j.ID, alertID); err != nil {
		return judgment.Judgment{}, err
	}
	j.AlertID = alertID
	return j, nil
}

func missingContextJSON(values []string) json.RawMessage {
	raw, err := json.Marshal(nonNilStrings(values))
	if err != nil {
		return json.RawMessage(`[]`)
	}
	return raw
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
func (s *Store) upsertHighRiskMarker(ctx context.Context, db judgmentExecer, j judgment.Judgment) error {
	if !s.sessionMemoryEnabled {
		return nil
	}
	if j.Shadow || j.Status != judgment.StatusSucceeded ||
		j.RiskScore < highRiskMarkerScore ||
		(j.Verdict != judgment.VerdictMalicious && j.Verdict != judgment.VerdictSuspicious) ||
		j.SessionID == "" || j.EventID == "" {
		return nil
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
		return err
	}
	excerpt := fmt.Sprintf("risk_score=%d verdict=%s", j.RiskScore, j.Verdict)
	_, err = db.Exec(ctx, `
INSERT INTO runtime_session_memory_keys
  (organization_id, session_id, event_id, kind, severity, source, excerpt,
   evidence_event_ids, observed_at, sequence)
SELECT $1, s.id, $3, 'high_risk', 'high', 'judgment', $4, $5::jsonb,
       COALESCE(e.observed_at, $6), COALESCE(e.sequence, 0)
FROM agent_sessions s
LEFT JOIN runtime_events e
  ON e.organization_id = s.organization_id
 AND e.session_id = s.id
 AND e.event_id = $3
WHERE s.organization_id = $1
  AND (s.id::text = $2
       OR (s.native_session_id = $2 AND s.endpoint_id = NULLIF($7, '')::uuid))
ORDER BY (s.id::text = $2) DESC, s.last_event_at DESC
LIMIT 1
ON CONFLICT DO NOTHING`,
		j.OrganizationID, j.SessionID, j.EventID, excerpt, rawEvidence, j.CreatedAt, j.EndpointID)
	return err
}

// upsertHighRiskMarkerTx isolates marker failures with a savepoint. A failed
// derived-marker statement must not abort the judgment transaction.
func (s *Store) upsertHighRiskMarkerTx(ctx context.Context, tx pgx.Tx, j judgment.Judgment) {
	if _, err := tx.Exec(ctx, "SAVEPOINT high_risk_marker"); err != nil {
		slog.Warn("创建高风险标记保存点失败", "event_id", j.EventID, "error", err)
		return
	}
	if err := s.upsertHighRiskMarker(ctx, tx, j); err != nil {
		if _, rbErr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT high_risk_marker"); rbErr != nil {
			slog.Warn("回滚高风险标记保存点失败", "event_id", j.EventID, "error", rbErr)
		}
		slog.Warn("写入高风险会话记忆标记失败", "event_id", j.EventID, "error", err)
		return
	}
	if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT high_risk_marker"); err != nil {
		slog.Warn("释放高风险标记保存点失败", "event_id", j.EventID, "error", err)
	}
}
