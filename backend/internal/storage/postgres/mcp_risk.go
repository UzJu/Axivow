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
	ids := make([]string, 0, len(servers))
	for _, server := range servers {
		ids = append(ids, server.AssetID)
	}
	byServer, err := s.listMCPRiskTools(ctx, orgID, ids)
	if err != nil {
		return nil, 0, err
	}
	now := time.Now().UTC()
	out := make([]inventory.MCPServerRisk, 0, len(servers))
	for _, server := range servers {
		out = append(out, inventory.AssessMCPServerRisk(server, byServer[server.AssetID], now))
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
	byServer, err := s.listMCPRiskTools(ctx, orgID, []string{server.AssetID})
	if err != nil {
		return inventory.MCPServerRisk{}, err
	}
	tools := byServer[server.AssetID]
	risk := inventory.AssessMCPServerRisk(server, tools, time.Now().UTC())
	for _, tool := range tools {
		risk.Tools = append(risk.Tools, inventory.MCPRiskTool{
			AssetID: tool.AssetID, Name: tool.Tool, Scope: tool.Scope, EndpointCount: tool.EndpointCount,
		})
	}
	return risk, nil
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
  %[2]s AS config,
  coalesce(bool_or(o.metadata->>'mcp_tools_coverage' = 'listed') FILTER (WHERE %[1]s), false) AS tools_listed
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND a.asset_type = 'mcp_server' AND a.id = $2
GROUP BY a.id, a.name, a.observed, a.approved, a.updated_at
HAVING count(*) FILTER (WHERE %[1]s) > 0`, mcpObservedPredicate, fmt.Sprintf(mcpServerConfigAggregate, mcpObservedPredicate))

	var item inventory.MCPServerSummary
	var config mcpServerConfig
	err := s.pool.QueryRow(ctx, q, orgID, assetID).Scan(&item.AssetID, &item.Name, &item.Observed, &item.Approved, &item.UpdatedAt,
		&item.EndpointCount, &item.ProductCount, &item.Products, &item.CoverageCount,
		&config, &item.ToolInventoryListed)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.MCPServerSummary{}, inventory.ErrNotFound
	}
	if err != nil {
		return inventory.MCPServerSummary{}, err
	}
	if item.Products == nil {
		item.Products = []string{}
	}
	config.apply(&item)
	return item, nil
}

// listMCPRiskTools matches each server asset to tool observations from the
// same endpoint and product. Server names alone can collide across products
// and installations, so they are only one part of the match.
func (s *Store) listMCPRiskTools(ctx context.Context, orgID string, serverIDs []string) (map[string][]inventory.MCPToolSummary, error) {
	if len(serverIDs) == 0 {
		return nil, nil
	}
	q := fmt.Sprintf(`
WITH server_endpoints AS (
  SELECT a.id AS server_id, a.name, o.endpoint_id, o.source_scope, o.source_key,
         coalesce(NULLIF(o.agent_product, ''), a.agent_product) AS product,
         o.metadata->>'mcp_tools_coverage' = 'listed' AS listed
  FROM assets a
  JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
  WHERE a.organization_id = $1 AND a.asset_type = 'mcp_server' AND a.id = ANY($2::uuid[])
    AND a.name <> '' AND %[1]s
), matched_obs AS (
  SELECT DISTINCT se.server_id, o.id AS obs_id,
         o.endpoint_id::text AS endpoint_id,
         o.last_seen_at, o.state, o.permission_state,
         o.metadata,
         a.id::text AS asset_id,
         se.name AS server,
         COALESCE(NULLIF(o.metadata->>'tool',''), '') AS tool,
         COALESCE(NULLIF(o.metadata->>'scope',''), NULLIF(o.source_scope,''), '') AS scope,
         COALESCE(NULLIF(v.content_hash,''), NULLIF(v.source_hash,''), '') AS effective_hash,
         COALESCE(v.content_hash,'') AS content_hash,
         COALESCE(v.source_hash,'') AS source_hash,
         v.created_at AS version_created_at
  FROM endpoint_asset_observations o
  JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
  JOIN server_endpoints se ON se.name = o.metadata->>'server' AND se.endpoint_id = o.endpoint_id
    AND se.product = coalesce(NULLIF(o.agent_product, ''), a.agent_product)
    AND CASE WHEN o.source_scope LIKE 'mcp-tool:listed:%%'
             THEN o.metadata->>'server_source_key' = se.source_key AND o.metadata->>'server_source_scope' = se.source_scope
             ELSE NOT coalesce(se.listed, false) END
  LEFT JOIN asset_versions v ON v.id = o.asset_version_id AND v.organization_id = o.organization_id
  WHERE o.organization_id = $1 AND a.asset_type = 'mcp_tool' AND o.metadata->>'tool' <> ''
), current_obs AS (
  SELECT * FROM matched_obs
  WHERE state = 'observed' AND permission_state IN ('observed', '')
), prior_versions AS (
  SELECT DISTINCT o.server_id, o.tool, o.scope,
         coalesce(NULLIF(v.content_hash, ''), NULLIF(v.source_hash, ''), '') AS hash,
         v.created_at AS at
  FROM current_obs o
  JOIN asset_versions v ON v.organization_id = $1 AND v.asset_id = o.asset_id::uuid
    AND v.created_at < o.version_created_at
  WHERE o.scope = 'server_listed'
)
SELECT g.server_id::text, g.server, g.tool, g.scope, g.asset_id, g.hash,
       g.content_hash, g.source_hash, g.truncated, g.deferred, g.endpoint_count,
       COALESCE(prev.hash, '') AS previous_hash,
       COALESCE(variants.items, '[]'::jsonb) AS hash_variants
FROM (
  SELECT server_id, server, tool, scope,
    COALESCE((array_agg(asset_id ORDER BY last_seen_at DESC, obs_id DESC))[1], '') AS asset_id,
    COALESCE((array_agg(effective_hash ORDER BY last_seen_at DESC, obs_id DESC) FILTER (WHERE effective_hash <> ''))[1], '') AS hash,
    COALESCE((array_agg(content_hash ORDER BY last_seen_at DESC, obs_id DESC) FILTER (WHERE content_hash <> ''))[1], '') AS content_hash,
    COALESCE((array_agg(source_hash ORDER BY last_seen_at DESC, obs_id DESC) FILTER (WHERE source_hash <> ''))[1], '') AS source_hash,
    bool_or(COALESCE(metadata->>'truncated','') = 'true') AS truncated,
    bool_or(COALESCE(metadata->>'is_deferred','') = 'true') AS deferred,
    count(DISTINCT endpoint_id) AS endpoint_count
  FROM current_obs
  GROUP BY server_id, server, tool, scope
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
    WHERE t.server_id = g.server_id AND t.tool = g.tool AND t.scope = g.scope
      AND t.effective_hash <> ''
    GROUP BY t.effective_hash
  ) x
) variants ON true
LEFT JOIN LATERAL (
  SELECT h.hash
  FROM (
    SELECT tv.effective_hash AS hash, tv.version_created_at AS at
    FROM matched_obs tv
    WHERE tv.server_id = g.server_id AND tv.tool = g.tool AND tv.scope = g.scope
    UNION ALL
    SELECT pv.hash, pv.at
    FROM prior_versions pv
    WHERE pv.server_id = g.server_id AND pv.tool = g.tool AND pv.scope = g.scope
  ) h
  WHERE g.hash <> '' AND h.hash <> '' AND h.hash <> g.hash
  ORDER BY h.at DESC, h.hash ASC
  LIMIT 1
) prev ON true
ORDER BY g.server_id, g.tool, g.scope`, mcpObservedPredicate)

	rows, err := s.pool.Query(ctx, q, orgID, serverIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]inventory.MCPToolSummary, len(serverIDs))
	for rows.Next() {
		var serverID string
		var item inventory.MCPToolSummary
		var variants []byte
		if err := rows.Scan(&serverID, &item.Server, &item.Tool, &item.Scope, &item.AssetID,
			&item.Hash, &item.ContentHash, &item.SourceHash,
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
		out[serverID] = append(out[serverID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Approval status is computed after scanning so the risk rules and the tool
	// catalogue share the same classification function.
	assetIDs := make([]string, 0)
	for _, tools := range out {
		for _, tool := range tools {
			assetIDs = append(assetIDs, tool.AssetID)
		}
	}
	approvals, err := s.loadApprovedHashes(ctx, orgID, assetIDs)
	if err != nil {
		return nil, err
	}
	for serverID, tools := range out {
		for i := range tools {
			status, approvedHash, approvedKind := inventory.ClassifyMCPToolDefinition(
				tools[i].ContentHash, tools[i].SourceHash, approvals[tools[i].AssetID])
			tools[i].ApprovalStatus = status
			tools[i].ApprovedHash = approvedHash
			tools[i].ApprovedHashKind = approvedKind
		}
		out[serverID] = tools
	}
	return out, nil
}
