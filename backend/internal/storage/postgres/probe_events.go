package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// probeEventName 是端点 Agent 上报的 OS 探针证据事件名。探针是高频点位观察
// （进程/socket/文件），只用于端点抽屉展示最近证据，不参与 Session、研判或
// 策略派生，因此写入独立的 endpoint_probe_events 有界表，不再进入
// runtime_events 热查询路径。
const probeEventName = "AxivowOSProbe"

// endpointProbeEventsKeep 是每个 (endpoint_id, agent_product) 保留的探针条数
// 上限。抽屉只展示最近 200 条，这里留出余量避免每次摄取都裁剪到贴边。
const endpointProbeEventsKeep = 400

// isProbeEvent reports whether the event is OS probe evidence. Event name is the
// canonical discriminator; surface ("os-probe") is descriptive metadata only.
func isProbeEvent(e runtime.Event) bool {
	return e.NativeEventName == probeEventName
}

// probeEventGroup identifies one retention bucket. Probe events normally carry
// an empty agent_product, but the bucket key keeps the product dimension so a
// future product-scoped probe cannot mix histories.
type probeEventGroup struct {
	EndpointID   string
	AgentProduct string
}

// probeEventGroups returns the de-duplicated retention buckets touched by one
// ingest batch.
func probeEventGroups(events []runtime.Event) []probeEventGroup {
	seen := make(map[string]struct{}, len(events))
	groups := make([]probeEventGroup, 0, len(events))
	for _, e := range events {
		key := e.EndpointID + "\x00" + e.AgentProduct
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		groups = append(groups, probeEventGroup{EndpointID: e.EndpointID, AgentProduct: e.AgentProduct})
	}
	return groups
}

// insertEndpointProbeEventsBatch writes one chunk of probe events with a single
// multi-row INSERT and returns the installation/event keys that were actually
// inserted. Conflicts on (organization_id, installation_id, event_id) keep the
// existing row, preserving the per-event ON CONFLICT DO NOTHING semantics.
//
// Probe events are not asset-linked, so the asset columns are always written as
// "none": the agent-reported asset id is not validated on this path and must not
// be trusted as a cross-tenant reference.
func insertEndpointProbeEventsBatch(ctx context.Context, tx pgx.Tx, orgID string, events []runtime.Event) (map[string]struct{}, error) {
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
				"($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
				base, base+1, base+2, base+3, base+4, base+5, base+6, base+7,
				base+8, base+9, base+10, base+11, base+12, base+13, base+14,
				base+15, base+16, base+17, base+18, base+19, base+20))
			args = append(args, orgID, e.InstallationID, e.EndpointID, e.EventID, e.Sequence,
				e.AgentProduct, e.ProductVersion, e.AdapterVersion, e.Surface, e.NativeEventName,
				e.NativeSchemaVersion, e.NativeAgentID, e.NativeToolID, e.SessionRunID,
				e.FieldCoverage, e.NormalizedJSON, e.NativePayload, e.ObservedAt,
				nil, nil, runtime.AssetLinkSourceNone)
		}
		query := `INSERT INTO endpoint_probe_events
  (organization_id, installation_id, endpoint_id, event_id, sequence,
   agent_product, product_version, adapter_version, surface, native_event_name,
   native_schema_version, session_run_id, native_agent_id, native_tool_id,
   field_coverage, normalized_fields, native_payload_json, observed_at,
   asset_id, asset_version_id, asset_link_source)
VALUES ` + strings.Join(values, ",") + `
ON CONFLICT (organization_id, installation_id, event_id) DO NOTHING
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

// pruneEndpointProbeEvents bounds each touched (endpoint, product) bucket to the
// most recent keep rows and drops rows past their retention deadline. Only the
// new bounded table is touched; runtime_events history is left intact.
//
// Concurrent ingest batches can briefly leave a bucket slightly above keep
// because each transaction ranks the rows visible to it; the next batch
// converges it. The bound is per bucket, so the table cannot grow with probe
// volume.
func pruneEndpointProbeEvents(ctx context.Context, tx pgx.Tx, orgID string, groups []probeEventGroup, keep int) error {
	if keep <= 0 {
		return nil
	}
	for _, group := range groups {
		if _, err := tx.Exec(ctx, `
DELETE FROM endpoint_probe_events AS e
USING (
    SELECT id,
           row_number() OVER (ORDER BY observed_at DESC, id DESC) AS rn,
           retention_until
    FROM endpoint_probe_events
    WHERE organization_id = $1 AND endpoint_id = $2 AND agent_product = $3
) ranked
WHERE e.id = ranked.id
  AND (ranked.rn > $4 OR ranked.retention_until < now())`,
			orgID, group.EndpointID, group.AgentProduct, keep); err != nil {
			return err
		}
	}
	return nil
}

// endpointProbeEvents reads the most recent probe evidence for one endpoint
// from the bounded table. The (organization_id, endpoint_id, observed_at DESC,
// id DESC) index serves both the filter and the order.
func (s *Store) endpointProbeEvents(ctx context.Context, orgID, endpointID string, limit int) ([]runtime.StoredEvent, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, event_id, sequence, agent_product, product_version, adapter_version, surface,
       native_event_name, native_schema_version, session_run_id, native_agent_id,
       native_tool_id, field_coverage, normalized_fields, native_payload_json, observed_at,
       COALESCE(asset_id::text, ''), COALESCE(asset_version_id::text, ''), asset_link_source
FROM endpoint_probe_events
WHERE organization_id = $1 AND endpoint_id = $2
ORDER BY observed_at DESC, id DESC
LIMIT $3`, orgID, endpointID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.StoredEvent
	for rows.Next() {
		event, err := scanStoredEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}
