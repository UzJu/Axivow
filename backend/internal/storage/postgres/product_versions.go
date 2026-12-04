package postgres

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/backend/internal/productversion"
)

// Version-bearing evidence is queried separately from the per-product sample
// used to show runs for which no version was observed.
func (s *Store) EndpointProductVersions(ctx context.Context, orgID, endpointID string, since time.Time) ([]productversion.Observation, error) {
	rows, err := s.pool.Query(ctx, `
WITH known AS MATERIALIZED (
 SELECT DISTINCT ON (e.session_id, e.session_run_id, e.agent_product, e.surface, e.product_version, e.native_schema_version)
        e.session_id, e.session_run_id AS run_id, e.agent_product, e.surface, e.product_version AS version,
        e.normalized_fields->>'_axivow_product_version_source' AS version_source,
        e.native_schema_version AS protocol, e.observed_at
 FROM runtime_events e
 WHERE e.organization_id = $1 AND e.endpoint_id = $2 AND e.observed_at >= $3
   AND e.source = 'agent' AND e.session_id IS NOT NULL AND left(e.native_event_name, 6) <> 'Axivow'
   AND e.product_version <> ''
   AND (e.agent_product, e.normalized_fields->>'_axivow_product_version_source') IN
       (('codex', 'codex-session-meta'), ('cursor', 'cursor-hook'), ('cline', 'cline-hook'), ('claude-code', 'claude-hook-tool-transcript'))
   AND length(e.product_version) <= 80 AND e.product_version ~ '^[0-9]+(\.[0-9]+){1,3}([-+][0-9A-Za-z.+-]+)?$'
 ORDER BY e.session_id, e.session_run_id, e.agent_product, e.surface, e.product_version, e.native_schema_version, e.observed_at DESC, e.id DESC
), products AS (
 SELECT DISTINCT agent_product FROM agent_sessions
 WHERE organization_id = $1 AND endpoint_id = $2 AND last_event_at >= $3
), sampled AS (
 SELECT DISTINCT ON (e.session_id, e.session_run_id, e.agent_product, e.surface, e.native_schema_version)
        e.session_id, e.session_run_id AS run_id, e.agent_product, e.surface, '' AS version, '' AS version_source,
        e.native_schema_version AS protocol, e.observed_at, e.sample_truncated
 FROM products p CROSS JOIN LATERAL (
   SELECT q.*, count(*) OVER () > 2048 AS sample_truncated
   FROM (
     SELECT e.session_id, e.session_run_id, e.agent_product, e.surface, e.native_schema_version, e.observed_at
     FROM runtime_events e
     WHERE e.organization_id = $1 AND e.endpoint_id = $2 AND e.observed_at >= $3 AND e.agent_product = p.agent_product
       AND e.source = 'agent' AND e.session_id IS NOT NULL AND left(e.native_event_name, 6) <> 'Axivow'
     ORDER BY e.observed_at DESC, e.id DESC LIMIT 2049
   ) q
 ) e
 ORDER BY e.session_id, e.session_run_id, e.agent_product, e.surface, e.native_schema_version, e.observed_at DESC
), limited_products AS (
 SELECT DISTINCT agent_product FROM sampled WHERE sample_truncated
), combined AS (
 SELECT * FROM known
 UNION ALL
 SELECT v.session_id, v.run_id, v.agent_product, v.surface, v.version, v.version_source, v.protocol, v.observed_at
 FROM sampled v WHERE NOT EXISTS (
   SELECT 1 FROM known k
   WHERE (k.session_id, k.run_id, k.agent_product, k.surface, k.protocol) = (v.session_id, v.run_id, v.agent_product, v.surface, v.protocol)
 )
), ranked_instances AS (
 SELECT v.*, s.agent_instance_id,
    row_number() OVER (PARTITION BY v.agent_product, s.agent_instance_id
                       ORDER BY (v.version <> '') DESC, v.observed_at DESC, v.session_id, v.run_id, v.version, v.protocol) AS instance_rank,
    l.agent_product IS NOT NULL AS sample_limited
 FROM combined v
 JOIN agent_sessions s ON s.id = v.session_id AND s.organization_id = $1 AND s.endpoint_id = $2 AND s.agent_product = v.agent_product
 LEFT JOIN limited_products l ON l.agent_product = v.agent_product
), ranked_products AS (
 SELECT i.*,
        row_number() OVER (PARTITION BY agent_product ORDER BY (version <> '') DESC, instance_rank, observed_at DESC, session_id, run_id, version, protocol) AS result_rank,
        count(*) OVER (PARTITION BY agent_product) > 100 AS result_limited
 FROM ranked_instances i
)
SELECT agent_product, surface, session_id::text, run_id, agent_instance_id,
       version, version_source, protocol, observed_at, result_limited OR sample_limited
FROM ranked_products WHERE result_rank <= 100
ORDER BY agent_product, result_rank`, orgID, endpointID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []productversion.Observation{}
	for rows.Next() {
		var item productversion.Observation
		if err := rows.Scan(&item.Product, &item.Surface, &item.SessionID, &item.RunID, &item.AgentInstanceID,
			&item.Version, &item.Source, &item.ProtocolVersion, &item.ObservedAt, &item.Truncated); err != nil {
			return nil, err
		}
		item.Validate()
		items = append(items, item)
	}
	return items, rows.Err()
}
