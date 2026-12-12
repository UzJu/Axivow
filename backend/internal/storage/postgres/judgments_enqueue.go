package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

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

// enqueueContinuousJudgmentJob queues a continuous judgment for one ordinary
// session event. It carries no alert id, only the internal session id. The
// shadow flag is not persisted as true: the worker derives it from the current
// async shadow switch and detection plan, so disabling shadow takes effect for
// events already queued. Job shadow stays an explicit override for callers that
// request a shadow pass (for example a manual re-judge).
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
VALUES ($1, NULL, $2, $3, $4, '', false, $5, now() + make_interval(secs => $6))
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
VALUES ($1, NULL, $2, $3, $4, '', false)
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
