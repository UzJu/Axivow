package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

var _ inventory.MCPServerRiskStore = (*Store)(nil)

// ListMCPServerRisks assesses one page of MCP Servers. It reuses the
// authoritative server aggregation, then loads the tool summaries for exactly
// those servers in a single grouped query instead of querying per server.
func (s *Store) ListMCPServerRisks(ctx context.Context, orgID string, filter inventory.MCPServerFilter, limit, offset int) ([]inventory.MCPServerRisk, int64, error) {
	servers, total, err := s.ListMCPServers(ctx, orgID, filter, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	names := make([]string, 0, len(servers))
	for _, server := range servers {
		if server.Name != "" {
			names = append(names, server.Name)
		}
	}
	tools, err := s.listMCPRiskTools(ctx, orgID, names)
	if err != nil {
		return nil, 0, err
	}
	byServer := make(map[string][]inventory.MCPToolSummary, len(servers))
	for _, tool := range tools {
		byServer[tool.Server] = append(byServer[tool.Server], tool)
	}
	now := time.Now().UTC()
	out := make([]inventory.MCPServerRisk, 0, len(servers))
	for _, server := range servers {
		out = append(out, inventory.AssessMCPServerRisk(server, byServer[server.Name], now))
	}
	return out, total, nil
}

// GetMCPServerRisk assesses one MCP Server by asset id. A server with no
// current observed configuration reports inventory.ErrNotFound, matching the
// catalogue, which never lists unobserved servers.
func (s *Store) GetMCPServerRisk(ctx context.Context, orgID, assetID string) (inventory.MCPServerRisk, error) {
	server, err := s.getMCPServerSummary(ctx, orgID, assetID)
	if err != nil {
		return inventory.MCPServerRisk{}, err
	}
	names := []string{}
	if server.Name != "" {
		names = append(names, server.Name)
	}
	tools, err := s.listMCPRiskTools(ctx, orgID, names)
	if err != nil {
		return inventory.MCPServerRisk{}, err
	}
	return inventory.AssessMCPServerRisk(server, tools, time.Now().UTC()), nil
}

// getMCPServerSummary mirrors the aggregate in ListMCPServers for a single
// asset id. The catalogue query is kept in mcp.go, so this focused variant
// cannot widen the list contract.
func (s *Store) getMCPServerSummary(ctx context.Context, orgID, assetID string) (inventory.MCPServerSummary, error) {
	q := fmt.Sprintf(`
SELECT a.id, a.name, a.observed, a.approved, a.updated_at,
  count(DISTINCT o.endpoint_id) FILTER (WHERE %[1]s) AS endpoint_count,
  count(DISTINCT o.agent_product) FILTER (WHERE %[1]s AND o.agent_product <> '') AS product_count,
  coalesce(array_agg(DISTINCT o.agent_product) FILTER (WHERE %[1]s AND o.agent_product <> ''), '{}'::text[]) AS products,
  count(*) FILTER (WHERE o.state = 'observed' AND NOT (%[1]s)) AS coverage_count,
  coalesce((array_agg(o.metadata->>'transport' ORDER BY o.last_seen_at DESC) FILTER (WHERE %[1]s))[1], '') AS transport,
  coalesce((array_agg(coalesce(o.metadata->>'command', o.metadata->>'endpoint') ORDER BY o.last_seen_at DESC) FILTER (WHERE %[1]s))[1], '') AS target
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND a.asset_type = 'mcp_server' AND a.id = $2
GROUP BY a.id, a.name, a.observed, a.approved, a.updated_at
HAVING count(*) FILTER (WHERE %[1]s) > 0`, mcpObservedPredicate)

	var item inventory.MCPServerSummary
	err := s.pool.QueryRow(ctx, q, orgID, assetID).Scan(&item.AssetID, &item.Name, &item.Observed, &item.Approved, &item.UpdatedAt,
		&item.EndpointCount, &item.ProductCount, &item.Products, &item.CoverageCount,
		&item.Transport, &item.Target)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.MCPServerSummary{}, inventory.ErrNotFound
	}
	if err != nil {
		return inventory.MCPServerSummary{}, err
	}
	if item.Products == nil {
		item.Products = []string{}
	}
	return item, nil
}

// listMCPRiskTools loads the identities, hashes and coverage flags needed by
// the risk rules for the given server names. It reuses the current/history
// semantics of ListMCPTools but scopes one statement to every server on the
// page, avoiding per-server queries; it does not page or expose the full tool
// catalogue response.
func (s *Store) listMCPRiskTools(ctx context.Context, orgID string, servers []string) ([]inventory.MCPToolSummary, error) {
	if len(servers) == 0 {
		return nil, nil
	}
	q := `
WITH current_obs AS (
  SELECT o.id AS obs_id,
         o.endpoint_id::text AS endpoint_id,
         o.last_seen_at,
         o.metadata,
         a.id::text AS asset_id,
         COALESCE(NULLIF(o.metadata->>'server',''), '') AS server,
         COALESCE(NULLIF(o.metadata->>'tool',''), '') AS tool,
         COALESCE(NULLIF(o.metadata->>'scope',''), NULLIF(o.source_scope,''), '') AS scope,
         COALESCE(NULLIF(v.content_hash,''), NULLIF(v.source_hash,''), '') AS effective_hash
  FROM endpoint_asset_observations o
  JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
  LEFT JOIN asset_versions v ON v.id = o.asset_version_id AND v.organization_id = o.organization_id
  WHERE o.organization_id = $1 AND a.asset_type = 'mcp_tool'
    AND o.state = 'observed'
    AND (o.permission_state = 'observed' OR o.permission_state = '')
    AND COALESCE(NULLIF(o.metadata->>'server',''), '') = ANY($2)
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
    -- 历史哈希只来自 asset_versions；无版本引用的观测不参与 previous_hash。
    AND o.asset_version_id IS NOT NULL
    AND COALESCE(NULLIF(o.metadata->>'server',''), '') = ANY($2)
)
SELECT g.server, g.tool, g.scope, g.asset_id, g.hash,
       g.truncated, g.deferred, g.endpoint_count,
       COALESCE(prev.hash, '') AS previous_hash,
       COALESCE(variants.items, '[]'::jsonb) AS hash_variants
FROM (
  SELECT server, tool, scope,
    COALESCE((array_agg(asset_id ORDER BY last_seen_at DESC, obs_id DESC))[1], '') AS asset_id,
    COALESCE((array_agg(effective_hash ORDER BY last_seen_at DESC, obs_id DESC) FILTER (WHERE effective_hash <> ''))[1], '') AS hash,
    bool_or(COALESCE(metadata->>'truncated','') = 'true') AS truncated,
    bool_or(COALESCE(metadata->>'is_deferred','') = 'true') AS deferred,
    count(DISTINCT endpoint_id) AS endpoint_count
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
ORDER BY g.server ASC, g.tool ASC, g.scope ASC`

	rows, err := s.pool.Query(ctx, q, orgID, servers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.MCPToolSummary
	for rows.Next() {
		var item inventory.MCPToolSummary
		var variants []byte
		if err := rows.Scan(&item.Server, &item.Tool, &item.Scope, &item.AssetID, &item.Hash,
			&item.Truncated, &item.Deferred, &item.EndpointCount,
			&item.PreviousHash, &variants); err != nil {
			return nil, err
		}
		item.HashVariants = []inventory.MCPToolHashVariant{}
		if len(variants) > 0 {
			if err := json.Unmarshal(variants, &item.HashVariants); err != nil {
				return nil, fmt.Errorf("解析 MCP 工具哈希分组: %w", err)
			}
		}
		item.Drift = len(item.HashVariants) > 1
		item.Changed = item.PreviousHash != "" && item.PreviousHash != item.Hash
		out = append(out, item)
	}
	return out, rows.Err()
}
