package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// Ingestion statements are chunked so a single PostgreSQL statement stays well
// below the 65535 bind-parameter limit while still replacing thousands of
// per-event round trips.
const (
	eventInsertChunkSize = 1000
	sessionBindChunkSize = 2000
	judgmentJobChunkSize = 1000
)

// eventKey is the runtime_events idempotency key: the same event id is only
// unique within one installation.
func eventKey(installationID, eventID string) string {
	return installationID + "\x00" + eventID
}

// insertRuntimeEventsBatch writes a chunk of events with one multi-row INSERT
// and returns the keys that were actually inserted. Conflicts on
// (installation_id, event_id) keep the existing row and are skipped, preserving
// the per-event ON CONFLICT DO NOTHING semantics.
func insertRuntimeEventsBatch(ctx context.Context, tx pgx.Tx, orgID string, events []runtime.Event) (map[string]struct{}, error) {
	inserted := make(map[string]struct{}, len(events))
	// Clock skew or a malicious producer can send an observed_at far in the
	// future. The session row is clamped, but the event row feeds the
	// incremental detection cursor, so it must use the same clamp or the cursor
	// jumps ahead and every later pass degrades to a full-window analysis.
	now := time.Now()
	for start := 0; start < len(events); start += eventInsertChunkSize {
		end := start + eventInsertChunkSize
		if end > len(events) {
			end = len(events)
		}
		chunk := events[start:end]
		args := make([]any, 0, len(chunk)*22)
		values := make([]string, 0, len(chunk))
		for i, e := range chunk {
			base := i*22 + 1
			values = append(values, fmt.Sprintf(
				"($%d,$%d,$%d,NULL,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
				base, base+1, base+2, base+3, base+4, base+5, base+6, base+7,
				base+8, base+9, base+10, base+11, base+12, base+13, base+14,
				base+15, base+16, base+17, base+18, base+19, base+20, base+21))
			args = append(args, orgID, e.InstallationID, e.EndpointID, e.EventID, e.Sequence,
				e.AgentProduct, e.ProductVersion, e.AdapterVersion, e.Surface, e.NativeEventName,
				e.NativeSchemaVersion, e.NativeAgentID, e.NativeToolID, e.SessionRunID,
				e.FieldCoverage, e.NormalizedJSON, e.NativePayload, clampObservedAt(e.ObservedAt, now),
				nullableID(e.AssetID), nullableID(e.AssetVersionID), e.AssetLinkSource, e.OSUserID)
		}
		query := `INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, session_id, event_id, sequence,
   agent_product, product_version, adapter_version, surface, native_event_name,
   native_schema_version, native_agent_id, native_tool_id, session_run_id,
   field_coverage, normalized_fields, native_payload_json, observed_at,
   asset_id, asset_version_id, asset_link_source, os_user_id)
VALUES ` + strings.Join(values, ",") + `
ON CONFLICT (installation_id, event_id) DO NOTHING
RETURNING installation_id, event_id`
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var installationID, eventID string
			if err := rows.Scan(&installationID, &eventID); err != nil {
				rows.Close()
				return nil, err
			}
			inserted[eventKey(installationID, eventID)] = struct{}{}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return inserted, nil
}

// bindEventSessionIDsBatch binds one session's accepted events to the internal
// session id in bulk. The (installation_id, event_id) pair is matched exactly,
// so events sharing an id across installations cannot be mis-bound.
func bindEventSessionIDsBatch(ctx context.Context, tx pgx.Tx, orgID, sessionID string, events []runtime.Event) error {
	for start := 0; start < len(events); start += sessionBindChunkSize {
		end := start + sessionBindChunkSize
		if end > len(events) {
			end = len(events)
		}
		chunk := events[start:end]
		installations := make([]string, 0, len(chunk))
		eventIDs := make([]string, 0, len(chunk))
		for _, e := range chunk {
			installations = append(installations, e.InstallationID)
			eventIDs = append(eventIDs, e.EventID)
		}
		if _, err := tx.Exec(ctx, `
UPDATE runtime_events AS e
SET session_id = $1
FROM unnest($3::text[], $4::text[]) AS v(installation_id, event_id)
WHERE e.organization_id = $2
  AND e.installation_id = v.installation_id
  AND e.event_id = v.event_id`, sessionID, orgID, installations, eventIDs); err != nil {
			return err
		}
	}
	return nil
}

// continuousJudgmentEntry is one deferred shadow judgment job collected during
// the ingest loop and written with a single multi-row statement.
type continuousJudgmentEntry struct {
	EventID     string
	SessionID   string
	TriggerKind string
}

func (e continuousJudgmentEntry) kind(fallback string) string {
	if e.TriggerKind != "" {
		return e.TriggerKind
	}
	return fallback
}

// judgmentTriggerRank orders pending-job triggers. A deep session_end job
// covers the whole session, so it supersedes a continuous job for the same
// session rather than being collapsed into it.
func judgmentTriggerRank(kind string) int {
	if kind == string(judgment.TriggerSessionEnd) {
		return 2
	}
	return 1
}

// mergeJudgmentEntries keeps one entry per session: the highest-priority trigger
// in arrival order. allSessions lists every merged session (continuous jobs to
// supersede); deepSessions lists the sessions whose pending deep job is also
// superseded by the new one.
func mergeJudgmentEntries(entries []continuousJudgmentEntry, triggerKind string) (merged []continuousJudgmentEntry, allSessions, deepSessions []string) {
	latest := make(map[string]continuousJudgmentEntry, len(entries))
	rank := make(map[string]int, len(entries))
	order := make([]string, 0, len(entries))
	for _, entry := range entries {
		if _, ok := latest[entry.SessionID]; !ok {
			order = append(order, entry.SessionID)
		}
		if r := judgmentTriggerRank(entry.kind(triggerKind)); r >= rank[entry.SessionID] {
			latest[entry.SessionID] = entry
			rank[entry.SessionID] = r
		}
	}
	merged = make([]continuousJudgmentEntry, 0, len(order))
	for _, sessionID := range order {
		entry := latest[sessionID]
		merged = append(merged, entry)
		allSessions = append(allSessions, entry.SessionID)
		if judgmentTriggerRank(entry.kind(triggerKind)) > 1 {
			deepSessions = append(deepSessions, entry.SessionID)
		}
	}
	return merged, allSessions, deepSessions
}

// insertContinuousJudgmentJobsBatch enqueues deferred session-event judgments.
// The unique (organization_id, event_id, trigger_kind, policy_version) index is
// still enforced, so re-ingesting the same event stays idempotent.
func insertContinuousJudgmentJobsBatch(ctx context.Context, tx pgx.Tx, orgID string, entries []continuousJudgmentEntry, triggerKind string) error {
	// Per-turn merge: one pending job per session is enough because the analyzer
	// reads the whole bounded session. Superseding older pending jobs cuts model
	// calls during tool bursts without losing the latest event. When a session
	// has both a continuous and a deep session_end entry, the deep one wins.
	entries, allSessions, deepSessions := mergeJudgmentEntries(entries, triggerKind)
	// Delete only the pending jobs the new entry actually supersedes. A
	// continuous event must never delete a queued deep session_end job; a new
	// deep job replaces both kinds for its session.
	if len(allSessions) > 0 {
		if _, err := tx.Exec(ctx, `
DELETE FROM runtime_judgment_jobs
WHERE organization_id = $1 AND alert_id IS NULL AND status = 'pending'
  AND trigger_kind = $2 AND session_id::text = ANY($3)`,
			orgID, string(judgment.TriggerSessionEvent), allSessions); err != nil {
			return err
		}
	}
	if len(deepSessions) > 0 {
		if _, err := tx.Exec(ctx, `
DELETE FROM runtime_judgment_jobs
WHERE organization_id = $1 AND alert_id IS NULL AND status = 'pending'
  AND trigger_kind = $2 AND session_id::text = ANY($3)`,
			orgID, string(judgment.TriggerSessionEnd), deepSessions); err != nil {
			return err
		}
	}
	for start := 0; start < len(entries); start += judgmentJobChunkSize {
		end := start + judgmentJobChunkSize
		if end > len(entries) {
			end = len(entries)
		}
		chunk := entries[start:end]
		args := make([]any, 0, len(chunk)*3+1)
		args = append(args, orgID)
		values := make([]string, 0, len(chunk))
		for i, entry := range chunk {
			base := i*3 + 2
			// shadow stays false: the processing runner derives it from the
			// current async shadow switch and detection plan, so a switch change
			// between enqueue and processing is honored instead of frozen here.
			values = append(values, fmt.Sprintf("($1,NULL,$%d,$%d,$%d,'',false)", base, base+1, base+2))
			args = append(args, entry.EventID, entry.SessionID, entry.kind(triggerKind))
		}
		query := `INSERT INTO runtime_judgment_jobs
  (organization_id, alert_id, event_id, session_id, trigger_kind, policy_version, shadow)
VALUES ` + strings.Join(values, ",") + `
ON CONFLICT DO NOTHING`
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}
