package postgres

import (
	"context"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const mcpObservedPredicate = `o.state = 'observed' AND (o.permission_state = 'observed' OR o.permission_state = '')`

func (s *Store) ListMCPServers(ctx context.Context, orgID string, filter inventory.MCPServerFilter, limit, offset int) ([]inventory.MCPServerSummary, int64, error) {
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
	where := `WHERE a.organization_id = $1 AND a.asset_type = 'mcp_server'`
	if filter.AssetID != "" {
		args = append(args, filter.AssetID)
		where += fmt.Sprintf(` AND a.id = $%d`, len(args))
	}
	having := `HAVING count(*) FILTER (WHERE ` + mcpObservedPredicate + `) > 0`
	if filter.AgentProduct != "" {
		args = append(args, filter.AgentProduct)
		having += fmt.Sprintf(` AND bool_or(o.agent_product = $%d)`, len(args))
	}
	if filter.EndpointID != "" {
		args = append(args, filter.EndpointID)
		having += fmt.Sprintf(` AND bool_or(o.endpoint_id = $%d)`, len(args))
	}
	if filter.EndpointHostname != "" {
		args = append(args, "%"+filter.EndpointHostname+"%")
		having += fmt.Sprintf(` AND bool_or(o.endpoint_id IN (SELECT id FROM endpoints WHERE organization_id = $1 AND hostname ILIKE $%d))`, len(args))
	}
	if filter.Query != "" {
		args = append(args, "%"+filter.Query+"%")
		having += fmt.Sprintf(` AND (a.name ILIKE $%d OR bool_or(o.metadata->>'command' ILIKE $%d) OR bool_or(o.metadata->>'endpoint' ILIKE $%d))`,
			len(args), len(args), len(args))
	}
	args = append(args, limit, offset)
	q := fmt.Sprintf(`
SELECT a.id, a.name, a.observed, a.approved, a.updated_at,
  count(DISTINCT o.endpoint_id) FILTER (WHERE %[1]s) AS endpoint_count,
  count(DISTINCT o.agent_product) FILTER (WHERE %[1]s AND o.agent_product <> '') AS product_count,
  coalesce(array_agg(DISTINCT o.agent_product) FILTER (WHERE %[1]s AND o.agent_product <> ''), '{}'::text[]) AS products,
  count(*) FILTER (WHERE o.state = 'observed' AND NOT (%[1]s)) AS coverage_count,
  coalesce((array_agg(o.metadata->>'transport' ORDER BY o.last_seen_at DESC) FILTER (WHERE %[1]s))[1], '') AS transport,
  coalesce((array_agg(coalesce(o.metadata->>'command', o.metadata->>'endpoint') ORDER BY o.last_seen_at DESC) FILTER (WHERE %[1]s))[1], '') AS target,
  count(*) OVER() AS total
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
%[2]s
GROUP BY a.id, a.name, a.observed, a.approved, a.updated_at
%[3]s
ORDER BY endpoint_count DESC, a.name ASC
LIMIT $%[4]d OFFSET $%[5]d`,
		mcpObservedPredicate, where, having, len(args)-1, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []inventory.MCPServerSummary
	var total int64
	for rows.Next() {
		var item inventory.MCPServerSummary
		if err := rows.Scan(&item.AssetID, &item.Name, &item.Observed, &item.Approved, &item.UpdatedAt,
			&item.EndpointCount, &item.ProductCount, &item.Products, &item.CoverageCount,
			&item.Transport, &item.Target, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

// MCPSummary 用一次分组扫描同时给出全局汇总和按产品分布：GROUPING SETS 的
// () 分组即原独立汇总查询，按 agent_product 的分组即原产品分布查询，空
// agent_product 分组不进入分布（与旧实现一致）。
func (s *Store) MCPSummary(ctx context.Context, orgID string) (inventory.MCPSummaryTotals, error) {
	totals := inventory.MCPSummaryTotals{ProductBreakdown: []inventory.MCPProductFacet{}}
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
SELECT o.agent_product,
  (count(DISTINCT o.asset_id) FILTER (WHERE %[1]s))::bigint AS assets,
  count(DISTINCT o.endpoint_id) FILTER (WHERE %[1]s) AS endpoints,
  count(DISTINCT o.agent_product) FILTER (WHERE %[1]s AND o.agent_product <> '') AS products,
  count(*) FILTER (WHERE o.state = 'observed' AND NOT (%[1]s)) AS coverage
FROM endpoint_asset_observations o
JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
WHERE o.organization_id = $1 AND a.asset_type = 'mcp_server'
GROUP BY GROUPING SETS ((o.agent_product), ())
ORDER BY 2 DESC, 1 ASC`, mcpObservedPredicate), orgID)
	if err != nil {
		return totals, err
	}
	defer rows.Close()
	for rows.Next() {
		var product *string
		var assets, endpoints, products, coverage int64
		if err := rows.Scan(&product, &assets, &endpoints, &products, &coverage); err != nil {
			return totals, err
		}
		if product == nil {
			totals.Servers = assets
			totals.Endpoints = endpoints
			totals.Products = products
			totals.Coverage = coverage
			continue
		}
		if *product == "" {
			continue
		}
		totals.ProductBreakdown = append(totals.ProductBreakdown, inventory.MCPProductFacet{
			AgentProduct: *product,
			Count:        assets,
		})
	}
	return totals, rows.Err()
}

func (s *Store) ListMCPUsage(ctx context.Context, orgID, assetID, query string, limit, offset int) ([]inventory.MCPUsageRow, int64, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	args := []any{orgID, assetID}
	where := ""
	if query != "" {
		args = append(args, "%"+query+"%")
		where = fmt.Sprintf(` AND (e.hostname ILIKE $%d OR o.agent_product ILIKE $%d OR o.source_scope ILIKE $%d)`, len(args), len(args), len(args))
	}
	args = append(args, limit, offset)
	q := fmt.Sprintf(`
SELECT o.endpoint_id, e.hostname, e.status, o.agent_product, o.source_scope,
       o.source_path, o.permission_state, o.state, o.last_seen_at, count(*) OVER() AS total
FROM endpoint_asset_observations o
JOIN endpoints e ON e.id = o.endpoint_id AND e.organization_id = o.organization_id
WHERE o.organization_id = $1 AND o.asset_id = $2%s
ORDER BY e.hostname ASC, o.source_scope ASC, o.agent_product ASC
LIMIT $%d OFFSET $%d`, where, len(args)-1, len(args))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []inventory.MCPUsageRow
	var total int64
	for rows.Next() {
		var item inventory.MCPUsageRow
		if err := rows.Scan(&item.EndpointID, &item.Hostname, &item.EndpointStatus, &item.AgentProduct,
			&item.SourceScope, &item.SourcePath, &item.PermissionState, &item.State, &item.LastSeenAt, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}
