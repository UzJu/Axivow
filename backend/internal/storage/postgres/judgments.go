package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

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
// deepJudgmentEvents trigger a deep full-chain pass at session end.
// SessionEnd carries no new action but is the right point to analyze the whole
// conversation once. Per-turn Stop is deliberately not a trigger: it fires on
// every turn and would multiply deep model calls.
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

// SessionJudgmentTokensSince reports tokens already spent on one session
// inside the rolling budget window.
func (s *Store) SessionJudgmentTokensSince(ctx context.Context, orgID, sessionID string, since time.Time) (int, error) {
	var total int
	err := s.pool.QueryRow(ctx, `
SELECT COALESCE(SUM(input_tokens + output_tokens), 0)::int
FROM runtime_judgments
WHERE organization_id = $1 AND session_id::text = $2 AND created_at >= $3`,
		orgID, sessionID, since).Scan(&total)
	return total, err
}

// JudgmentStatusSummary aggregates recent judgments for one organization. Only
// budget-related skips count as budget_paused; gate/sampling skips stay in
// skipped_other so the console never overstates budget protection.
func (s *Store) JudgmentStatusSummary(ctx context.Context, orgID string, since time.Time) (judgment.StatusSummary, error) {
	var summary judgment.StatusSummary
	err := s.pool.QueryRow(ctx, `
SELECT COUNT(*),
       COUNT(*) FILTER (WHERE status = 'succeeded'),
       COUNT(*) FILTER (WHERE status = 'failed'),
       COUNT(*) FILTER (WHERE status = 'undetermined'),
       COUNT(*) FILTER (WHERE status = 'skipped_budget'
                         AND error_code IN ('session_token_budget','budget_exceeded')),
       COUNT(*) FILTER (WHERE status = 'skipped_budget'
                         AND error_code NOT IN ('session_token_budget','budget_exceeded')),
       MAX(created_at)
FROM runtime_judgments
WHERE organization_id = $1 AND created_at >= $2`, orgID, since).
		Scan(&summary.Total, &summary.Succeeded, &summary.Failed, &summary.Undetermined,
			&summary.BudgetPaused, &summary.SkippedOther, &summary.LatestAt)
	return summary, err
}

func (s *Store) ClaimJob(ctx context.Context) (judgment.Job, error) {
	var job judgment.Job
	err := s.pool.QueryRow(ctx, `
UPDATE runtime_judgment_jobs AS j
SET status = 'running', attempt = attempt + 1, updated_at = now()
WHERE j.id = (
  SELECT j2.id FROM runtime_judgment_jobs j2
  WHERE j2.status = 'pending' AND j2.available_at <= now()
    AND (j2.session_id IS NULL OR NOT EXISTS (
      SELECT 1 FROM runtime_judgment_jobs r
      WHERE r.organization_id = j2.organization_id
        AND r.session_id = j2.session_id
        AND r.status = 'running'
        AND r.updated_at > now() - interval '10 minutes'))
  ORDER BY j2.created_at ASC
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
		// The judgment identity already exists (for example a second trigger
		// kind judged the same event). Derived projections must follow the
		// persisted conclusion, not this run's possibly different one: an
		// existing alert id also means the detection row was already
		// aggregated, so upsertAIAlert must not increment it again.
		j.Verdict = existing.Verdict
		j.RiskScore = existing.RiskScore
		j.Status = existing.Status
		j.Shadow = existing.Shadow
		j.Categories = existing.Categories
		j.Evidence = existing.Evidence
		j.AlertID = existing.AlertID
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

// CompleteJudgmentJobWithoutResult marks a claimed job succeeded without
// inserting a judgment row. It is used for repeated hard-budget skips, which
// are one session state rather than a per-event conclusion.
func (s *Store) CompleteJudgmentJobWithoutResult(ctx context.Context, job judgment.Job) error {
	_, err := s.pool.Exec(ctx, `
UPDATE runtime_judgment_jobs
SET status = 'succeeded', updated_at = now()
WHERE id = $1 AND attempt = $2 AND status = 'running'`, job.ID, job.Attempt)
	return err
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
