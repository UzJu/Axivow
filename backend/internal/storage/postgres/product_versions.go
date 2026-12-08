package postgres

import (
	"context"
	"strconv"
	"time"

	"github.com/UzJu/Axivow/backend/internal/productversion"
)

// EndpointProductVersions retains the per-product limit for existing callers.
func (s *Store) EndpointProductVersions(ctx context.Context, orgID, endpointID string, since time.Time) ([]productversion.Observation, error) {
	page, err := s.endpointProductVersions(ctx, orgID, endpointID, since, time.Now().UTC(), 100, 0, true)
	return page.Rows, err
}

func (s *Store) EndpointProductVersionsPage(ctx context.Context, orgID, endpointID string, since, until time.Time, limit int, offset int64) (productversion.Page, error) {
	return s.endpointProductVersions(ctx, orgID, endpointID, since, until, limit, offset, false)
}

func (s *Store) endpointProductVersions(ctx context.Context, orgID, endpointID string, since, until time.Time, limit int, offset int64, legacy bool) (productversion.Page, error) {
	rows, err := s.pool.Query(ctx, `
WITH images AS MATERIALIZED (
 SELECT e.id, e.session_id, e.session_run_id AS run_id, e.surface, e.native_schema_version AS protocol, e.observed_at,
        j.value->>'instance_id' AS launch_id, j.value->>'path' AS path, j.value->>'observed_at' AS collected_at, j.value->>'source' AS launch_source,
        j.value->>'release_hint' AS release_hint, j.value->>'sha256' AS digest, j.value->>'size' AS image_size
 FROM runtime_events e
 CROSS JOIN LATERAL (SELECT e.normalized_fields->'_axivow_claude_launch_image' AS value) j
 WHERE e.organization_id = $1 AND e.endpoint_id = $2 AND e.observed_at >= $3 AND e.observed_at <= $4
   AND e.source = 'agent' AND e.session_id IS NOT NULL AND left(e.native_event_name, 6) <> 'Axivow'
   AND e.agent_product = 'claude-code'
   AND (j.value->>'source' = 'claude-windows-mapped-image' OR (
        j.value->>'source' IN ('claude-linux-proc-exe', 'claude-macos-proc-image')
        AND left(j.value->>'path', 1) = '/' AND j.value->>'release_hint' ~ '^[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}$'
        AND j.value->>'sha256' ~ '^[0-9a-f]{64}$' AND j.value->>'size' ~ '^[0-9]{1,10}$'
   ))
   AND j.value->>'instance_id' ~ '^claude-launch-[0-9a-f]{32}$'
   AND length(j.value->>'path') BETWEEN 1 AND 32767 AND length(j.value->>'observed_at') BETWEEN 20 AND 35
), known AS MATERIALIZED (
 SELECT DISTINCT ON (e.session_id, e.session_run_id, e.agent_product, e.surface, e.product_version, e.native_schema_version, coalesce(i.launch_id, ''))
        e.session_id, e.session_run_id AS run_id, e.agent_product, e.surface, e.product_version AS version,
        coalesce(e.normalized_fields->>'_axivow_product_version_source', '') AS version_source,
        e.native_schema_version AS protocol, e.observed_at, coalesce(i.launch_id, '') AS launch_id
 FROM runtime_events e LEFT JOIN images i ON i.id = e.id
 WHERE e.organization_id = $1 AND e.endpoint_id = $2 AND e.observed_at >= $3 AND e.observed_at <= $4
   AND e.source = 'agent' AND e.session_id IS NOT NULL AND left(e.native_event_name, 6) <> 'Axivow'
   AND e.product_version <> ''
   AND (e.agent_product, e.normalized_fields->>'_axivow_product_version_source') IN
       (('codex', 'codex-session-meta'), ('cursor', 'cursor-hook'), ('cline', 'cline-hook'), ('claude-code', 'claude-hook-tool-transcript'),
        ('deepseek-harness', 'dsh-runtime-manifest'), ('antigravity', 'antigravity-hook'), ('antigravity','antigravity-runtime-executable'))
   AND length(e.product_version) <= 80 AND e.product_version ~ '^[0-9]+(\.[0-9]+){1,3}([-+][0-9A-Za-z.+-]+)?$'
 ORDER BY e.session_id, e.session_run_id, e.agent_product, e.surface, e.product_version, e.native_schema_version, coalesce(i.launch_id, ''), e.observed_at DESC, e.id DESC
), activity AS (
 SELECT DISTINCT ON (e.session_id, e.session_run_id, e.agent_product, e.surface, e.native_schema_version)
        e.session_id, e.session_run_id AS run_id, e.agent_product, e.surface,
        e.native_schema_version AS protocol, e.observed_at
 FROM runtime_events e
 WHERE e.organization_id = $1 AND e.endpoint_id = $2 AND e.observed_at >= $3 AND e.observed_at <= $4
   AND e.source = 'agent' AND e.session_id IS NOT NULL AND left(e.native_event_name, 6) <> 'Axivow'
 ORDER BY e.session_id, e.session_run_id, e.agent_product, e.surface, e.native_schema_version, e.observed_at DESC, e.id DESC
), combined AS (
 SELECT * FROM known
 UNION ALL
 SELECT i.session_id, i.run_id, 'claude-code', i.surface, '', '', i.protocol, max(i.observed_at), i.launch_id
 FROM images i WHERE NOT EXISTS (
   SELECT 1 FROM known k
   WHERE (k.session_id, k.run_id, k.agent_product, k.surface, k.protocol, k.launch_id) = (i.session_id, i.run_id, 'claude-code', i.surface, i.protocol, i.launch_id)
 )
 GROUP BY i.session_id, i.run_id, i.surface, i.protocol, i.launch_id
 UNION ALL
 SELECT v.session_id, v.run_id, v.agent_product, v.surface, '', '', v.protocol, v.observed_at, ''
 FROM activity v WHERE NOT EXISTS (
   SELECT 1 FROM known k
   WHERE (k.session_id, k.run_id, k.agent_product, k.surface, k.protocol) = (v.session_id, v.run_id, v.agent_product, v.surface, v.protocol)
 ) AND NOT EXISTS (
   SELECT 1 FROM images i
   WHERE (i.session_id, i.run_id, 'claude-code', i.surface, i.protocol) = (v.session_id, v.run_id, v.agent_product, v.surface, v.protocol)
 )
), launch_paths AS (
 SELECT session_id, run_id, surface, protocol, launch_id, count(DISTINCT ROW(launch_source, CASE WHEN launch_source = 'claude-windows-mapped-image' THEN lower(path) ELSE path END,
                                  release_hint, digest, image_size)) > 1 AS conflict,
        (array_agg(path ORDER BY observed_at DESC, id DESC))[1] AS path,
        (array_agg(collected_at ORDER BY observed_at DESC, id DESC))[1] AS collected_at,
        min(launch_source) AS launch_source, min(release_hint) AS release_hint, min(digest) AS digest, min(image_size) AS image_size
 FROM images GROUP BY session_id, run_id, surface, protocol, launch_id
), ranked_instances AS (
 SELECT v.*, s.agent_instance_id,
    s.os_user_id, l.path, l.collected_at, l.conflict, l.launch_source, l.release_hint, l.digest, l.image_size,
    row_number() OVER (PARTITION BY v.agent_product, s.os_user_id, coalesce(nullif(v.launch_id, ''), s.agent_instance_id)
                       ORDER BY v.observed_at DESC, v.session_id, v.run_id, v.surface, v.version, v.protocol, v.launch_id) AS instance_rank
 FROM combined v
 JOIN agent_sessions s ON s.id = v.session_id AND s.organization_id = $1 AND s.endpoint_id = $2 AND s.agent_product = v.agent_product
 LEFT JOIN launch_paths l USING (session_id, run_id, surface, protocol, launch_id)
), ranked_products AS MATERIALIZED (
 SELECT i.*,
        row_number() OVER (PARTITION BY agent_product ORDER BY instance_rank, observed_at DESC, session_id, run_id, surface, version, protocol, launch_id) AS result_rank,
        count(*) OVER (PARTITION BY agent_product) > $5 AS result_limited
 FROM ranked_instances i
), totals AS (
 SELECT count(*) AS total, coalesce(array_agg(DISTINCT agent_product), '{}'::text[]) AS products FROM ranked_products
)
SELECT totals.total, totals.products, p.agent_product, p.surface, p.session_id::text, p.run_id, p.agent_instance_id,
       p.version, p.version_source, p.protocol, p.observed_at, p.result_limited, p.launch_id, p.path, p.collected_at, p.conflict, p.launch_source, p.release_hint, p.digest, p.image_size
FROM totals LEFT JOIN LATERAL (
 SELECT * FROM ranked_products
 WHERE NOT $7 OR result_rank <= $5
 ORDER BY result_rank, agent_product
 LIMIT CASE WHEN $7 THEN NULL ELSE $5 END OFFSET $6
) p ON true
ORDER BY p.result_rank, p.agent_product`, orgID, endpointID, since, until, limit, offset, legacy)
	if err != nil {
		return productversion.Page{}, err
	}
	defer rows.Close()
	page := productversion.Page{Rows: []productversion.Observation{}}
	for rows.Next() {
		var product, surface, session, run, instance, version, source, protocol *string
		var observed *time.Time
		var limited, conflict *bool
		var launchID, path, collected, launchSource, release, digest, imageSize *string
		if err := rows.Scan(&page.Total, &page.Products, &product, &surface, &session, &run, &instance,
			&version, &source, &protocol, &observed, &limited, &launchID, &path, &collected, &conflict, &launchSource, &release, &digest, &imageSize); err != nil {
			return productversion.Page{}, err
		}
		if product == nil { // The total still exists if the requested page is empty.
			continue
		}
		item := productversion.Observation{
			Product: *product, Surface: *surface, SessionID: *session, RunID: *run, AgentInstanceID: *instance,
			Version: *version, Source: *source, ProtocolVersion: *protocol, ObservedAt: *observed, Truncated: legacy && *limited,
		}
		if launchID != nil && *launchID != "" {
			item.LaunchInstanceID = *launchID
			item.LaunchConflict = conflict != nil && *conflict
			if !item.LaunchConflict && path != nil && collected != nil && launchSource != nil {
				if t, err := time.Parse(time.RFC3339Nano, *collected); err == nil {
					t = t.UTC()
					if *launchSource == "claude-windows-mapped-image" {
						item.LaunchPath, item.LaunchSource, item.LaunchObservedAt = *path, *launchSource, &t
					} else if release != nil && digest != nil && imageSize != nil {
						if size, err := strconv.ParseInt(*imageSize, 10, 64); err == nil && size > 0 && size <= 1<<30 {
							item.LaunchClaim = &productversion.LaunchClaim{Path: *path, Source: *launchSource, Release: *release, Digest: *digest, Size: size, ObservedAt: t}
						}
					}
				}
			}
		}
		item.Validate()
		page.Rows = append(page.Rows, item)
	}
	return page, rows.Err()
}
