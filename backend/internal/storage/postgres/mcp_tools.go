package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// mcpToolObsFilter builds the shared observation filter used by both the
// current-observation CTE and the version-history CTE. The caller starts args
// with the organization id; placeholders therefore stay valid when the same
// clause is embedded twice in one statement.
func mcpToolObsFilter(filter inventory.MCPToolFilter, args *[]any) string {
	where := ""
	if filter.Query != "" {
		*args = append(*args, "%"+filter.Query+"%")
		n := len(*args)
		where += fmt.Sprintf(` AND (COALESCE(o.metadata->>'server','') ILIKE $%[1]d
			OR COALESCE(o.metadata->>'tool','') ILIKE $%[1]d
			OR COALESCE(o.metadata->>'scope', o.source_scope) ILIKE $%[1]d
			OR o.source_key ILIKE $%[1]d
			OR a.name ILIKE $%[1]d)`, n)
	}
	if filter.Server != "" {
		*args = append(*args, filter.Server)
		where += fmt.Sprintf(` AND COALESCE(NULLIF(o.metadata->>'server',''), '') = $%d`, len(*args))
	}
	if filter.Tool != "" {
		*args = append(*args, filter.Tool)
		where += fmt.Sprintf(` AND COALESCE(NULLIF(o.metadata->>'tool',''), '') = $%d`, len(*args))
	}
	if filter.Scope != "" {
		*args = append(*args, filter.Scope)
		where += fmt.Sprintf(` AND COALESCE(NULLIF(o.metadata->>'scope',''), NULLIF(o.source_scope,''), '') = $%d`, len(*args))
	}
	if filter.AgentProduct != "" {
		*args = append(*args, filter.AgentProduct)
		where += fmt.Sprintf(` AND o.agent_product = $%d`, len(*args))
	}
	if filter.EndpointID != "" {
		*args = append(*args, filter.EndpointID)
		where += fmt.Sprintf(` AND o.endpoint_id = $%d`, len(*args))
	}
	if filter.EndpointHostname != "" {
		*args = append(*args, "%"+filter.EndpointHostname+"%")
		where += fmt.Sprintf(` AND o.endpoint_id IN (SELECT id FROM endpoints WHERE organization_id = $1 AND hostname ILIKE $%d)`, len(*args))
	}
	return where
}

// ListMCPTools aggregates per-tool MCP assets across endpoints. Grouping is by
// the Agent-reported (server, tool, scope); the effective hash prefers
// content_hash and falls back to source_hash. Endpoint disagreement is
// reported as hash variants rather than silently choosing one endpoint.
func (s *Store) ListMCPTools(ctx context.Context, orgID string, filter inventory.MCPToolFilter, limit, offset int) ([]inventory.MCPToolSummary, int64, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	args := []any{orgID}
	where := mcpToolObsFilter(filter, &args)

	// history deliberately has no state/permission predicate: a removed
	// observation still carries the version that preceded the current hash.
	q := fmt.Sprintf(`
WITH current_obs AS (
  SELECT o.id AS obs_id,
         o.asset_id::text AS asset_id,
         o.endpoint_id::text AS endpoint_id,
         o.agent_product,
         o.source_key,
         o.first_seen_at,
         o.last_seen_at,
         o.metadata,
         COALESCE(NULLIF(o.metadata->>'server',''), '') AS server,
         COALESCE(NULLIF(o.metadata->>'tool',''), '') AS tool,
         COALESCE(NULLIF(o.metadata->>'scope',''), NULLIF(o.source_scope,''), '') AS scope,
         COALESCE(NULLIF(v.content_hash,''), NULLIF(v.source_hash,''), '') AS effective_hash,
         COALESCE(v.content_hash,'') AS content_hash,
         COALESCE(v.source_hash,'') AS source_hash,
         v.created_at AS version_created_at
  FROM endpoint_asset_observations o
  JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
  LEFT JOIN asset_versions v ON v.id = o.asset_version_id AND v.organization_id = o.organization_id
  WHERE o.organization_id = $1 AND a.asset_type = 'mcp_tool'
    AND o.state = 'observed'
    AND (o.permission_state = 'observed' OR o.permission_state = '')%[1]s
), history AS (
  SELECT COALESCE(NULLIF(o.metadata->>'server',''), '') AS server,
         COALESCE(NULLIF(o.metadata->>'tool',''), '') AS tool,
         COALESCE(NULLIF(o.metadata->>'scope',''), NULLIF(o.source_scope,''), '') AS scope,
         COALESCE(NULLIF(v.content_hash,''), NULLIF(v.source_hash,''), '') AS hash,
         v.created_at
  FROM endpoint_asset_observations o
  JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
  LEFT JOIN asset_versions v ON v.id = o.asset_version_id AND v.organization_id = o.organization_id
  WHERE o.organization_id = $1 AND a.asset_type = 'mcp_tool'
    -- 历史版本哈希只来自 asset_versions；没有版本引用的观测永远不产生 hash，
    -- 这里提前排除，避免历史 CTE 扫描全部观测行。
    AND o.asset_version_id IS NOT NULL%[1]s
)
SELECT g.asset_id, g.server, g.tool, g.scope, g.source_key,
       g.hash, g.content_hash, g.source_hash, g.hash_version,
       g.truncated, g.deferred, g.changed_at, g.first_seen_at, g.last_seen_at,
       g.endpoint_count, g.product_count, g.products,
       COALESCE(prev.hash, '') AS previous_hash,
       COALESCE(variants.items, '[]'::jsonb) AS hash_variants,
       g.total
FROM (
  SELECT
    (array_agg(asset_id ORDER BY last_seen_at DESC, obs_id DESC))[1] AS asset_id,
    server, tool, scope,
    (array_agg(source_key ORDER BY last_seen_at DESC, obs_id DESC))[1] AS source_key,
    COALESCE((array_agg(effective_hash ORDER BY last_seen_at DESC, obs_id DESC) FILTER (WHERE effective_hash <> ''))[1], '') AS hash,
    COALESCE((array_agg(content_hash ORDER BY last_seen_at DESC, obs_id DESC) FILTER (WHERE content_hash <> ''))[1], '') AS content_hash,
    COALESCE((array_agg(source_hash ORDER BY last_seen_at DESC, obs_id DESC) FILTER (WHERE source_hash <> ''))[1], '') AS source_hash,
    COALESCE((array_agg(metadata->>'hash_version' ORDER BY last_seen_at DESC, obs_id DESC) FILTER (WHERE COALESCE(metadata->>'hash_version','') <> ''))[1], '') AS hash_version,
    bool_or(COALESCE(metadata->>'truncated','') = 'true') AS truncated,
    bool_or(COALESCE(metadata->>'is_deferred','') = 'true') AS deferred,
    (array_agg(version_created_at ORDER BY last_seen_at DESC, obs_id DESC))[1] AS changed_at,
    min(first_seen_at) AS first_seen_at,
    max(last_seen_at) AS last_seen_at,
    count(DISTINCT endpoint_id) AS endpoint_count,
    count(DISTINCT agent_product) FILTER (WHERE agent_product <> '') AS product_count,
    COALESCE(array_agg(DISTINCT agent_product) FILTER (WHERE agent_product <> ''), '{}'::text[]) AS products,
    count(*) OVER() AS total
  FROM current_obs
  GROUP BY server, tool, scope
) g
LEFT JOIN LATERAL (
  SELECT COALESCE(jsonb_agg(jsonb_build_object(
           'hash', x.hash,
           'endpoint_count', x.endpoint_count,
           'endpoints', x.endpoints
         ) ORDER BY x.endpoint_count DESC, x.hash), '[]'::jsonb) AS items
  FROM (
    SELECT t.effective_hash AS hash,
           count(DISTINCT t.endpoint_id) AS endpoint_count,
           (array_agg(DISTINCT t.endpoint_id ORDER BY t.endpoint_id))[1:20] AS endpoints
    FROM current_obs t
    WHERE t.server = g.server AND t.tool = g.tool AND t.scope = g.scope
      AND t.effective_hash <> ''
    GROUP BY t.effective_hash
  ) x
) variants ON true
LEFT JOIN LATERAL (
  SELECT h.hash
  FROM (
    SELECT tv.hash, max(tv.created_at) AS at
    FROM history tv
    WHERE tv.server = g.server AND tv.tool = g.tool AND tv.scope = g.scope
      AND g.hash <> '' AND tv.hash <> '' AND tv.hash <> g.hash
    GROUP BY tv.hash
  ) h
  ORDER BY h.at DESC, h.hash ASC
  LIMIT 1
) prev ON true
ORDER BY g.server ASC, g.tool ASC, g.scope ASC
LIMIT $%[2]d OFFSET $%[3]d`, where,
		// Argument index computed after all filters were appended.
		len(args)+1, len(args)+2)
	args = append(args, limit, offset)

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []inventory.MCPToolSummary
	var total int64
	for rows.Next() {
		var item inventory.MCPToolSummary
		var variants []byte
		if err := rows.Scan(
			&item.AssetID, &item.Server, &item.Tool, &item.Scope, &item.SourceKey,
			&item.Hash, &item.ContentHash, &item.SourceHash, &item.HashVersion,
			&item.Truncated, &item.Deferred, &item.ChangedAt, &item.FirstSeenAt, &item.LastSeenAt,
			&item.EndpointCount, &item.ProductCount, &item.Products,
			&item.PreviousHash, &variants, &total,
		); err != nil {
			return nil, 0, err
		}
		item.HashVariants = []inventory.MCPToolHashVariant{}
		if len(variants) > 0 {
			if err := json.Unmarshal(variants, &item.HashVariants); err != nil {
				return nil, 0, fmt.Errorf("解析 MCP 工具哈希分组: %w", err)
			}
		}
		item.Drift = len(item.HashVariants) > 1
		item.Changed = item.PreviousHash != "" && item.PreviousHash != item.Hash
		if item.Products == nil {
			item.Products = []string{}
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(out) > 0 {
		ids := make([]string, 0, len(out))
		for _, item := range out {
			ids = append(ids, item.AssetID)
		}
		approvals, err := s.loadApprovedHashes(ctx, orgID, ids)
		if err != nil {
			return nil, 0, err
		}
		for i := range out {
			status, approvedHash, approvedKind := inventory.ClassifyMCPToolDefinition(
				out[i].ContentHash, out[i].SourceHash, approvals[out[i].AssetID])
			out[i].ApprovalStatus = status
			out[i].ApprovedHash = approvedHash
			out[i].ApprovedHashKind = approvedKind
		}
	}
	return out, total, nil
}
