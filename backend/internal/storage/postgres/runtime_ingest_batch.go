package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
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
	for start := 0; start < len(events); start += eventInsertChunkSize {
		end := start + eventInsertChunkSize
		if end > len(events) {
			end = len(events)
		}
		chunk := events[start:end]
		args := make([]any, 0, len(chunk)*21)
		values := make([]string, 0, len(chunk))
		for i, e := range chunk {
			base := i*21 + 1
			values = append(values, fmt.Sprintf(
				"($%d,$%d,$%d,NULL,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
				base, base+1, base+2, base+3, base+4, base+5, base+6, base+7,
				base+8, base+9, base+10, base+11, base+12, base+13, base+14,
				base+15, base+16, base+17, base+18, base+19, base+20))
			args = append(args, orgID, e.InstallationID, e.EndpointID, e.EventID, e.Sequence,
				e.AgentProduct, e.ProductVersion, e.AdapterVersion, e.Surface, e.NativeEventName,
				e.NativeSchemaVersion, e.NativeAgentID, e.NativeToolID, e.SessionRunID,
				e.FieldCoverage, e.NormalizedJSON, e.NativePayload, e.ObservedAt,
				nullableID(e.AssetID), nullableID(e.AssetVersionID), e.AssetLinkSource)
		}
		query := `INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, session_id, event_id, sequence,
   agent_product, product_version, adapter_version, surface, native_event_name,
   native_schema_version, native_agent_id, native_tool_id, session_run_id,
   field_coverage, normalized_fields, native_payload_json, observed_at,
   asset_id, asset_version_id, asset_link_source)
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

// insertContinuousJudgmentJobsBatch enqueues deferred session-event judgments.
// The unique (organization_id, event_id, trigger_kind, policy_version) index is
// still enforced, so re-ingesting the same event stays idempotent.
func insertContinuousJudgmentJobsBatch(ctx context.Context, tx pgx.Tx, orgID string, entries []continuousJudgmentEntry, triggerKind string) error {
	// Per-turn merge: one pending continuous job per session is enough because
	// the analyzer reads the whole bounded session. Superseding older pending
	// jobs cuts model calls during tool bursts without losing the latest event.
	latest := make(map[string]continuousJudgmentEntry, len(entries))
	order := make([]string, 0, len(entries))
	for _, entry := range entries {
		if _, ok := latest[entry.SessionID]; !ok {
			order = append(order, entry.SessionID)
		}
		latest[entry.SessionID] = entry
	}
	entries = entries[:0]
	for _, sessionID := range order {
		entries = append(entries, latest[sessionID])
	}
	if len(entries) > 0 {
		sessions := make([]string, 0, len(entries))
		for _, entry := range entries {
			sessions = append(sessions, entry.SessionID)
		}
		if _, err := tx.Exec(ctx, `
DELETE FROM runtime_judgment_jobs
WHERE organization_id = $1 AND alert_id IS NULL AND status = 'pending'
  AND session_id::text = ANY($2)`, orgID, sessions); err != nil {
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
			values = append(values, fmt.Sprintf("($1,NULL,$%d,$%d,$%d,'',true)", base, base+1, base+2))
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
