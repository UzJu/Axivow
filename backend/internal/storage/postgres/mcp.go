package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// Keep the displayed target and the rule inputs tied to the same observation.
const mcpServerConfigAggregate = `coalesce((array_agg(jsonb_build_object(
  'transport', o.metadata->>'transport', 'command', o.metadata->>'command',
  'endpoint', o.metadata->>'endpoint', 'args', o.metadata->'args',
  'tool_inventory_issue', o.metadata->>'mcp_tools_probe_error')
  ORDER BY o.last_seen_at DESC, o.id DESC) FILTER (WHERE %s))[1], '{}'::jsonb)`

type mcpServerConfig struct {
	Transport          string          `json:"transport"`
	Command            string          `json:"command"`
	Endpoint           string          `json:"endpoint"`
	Args               json.RawMessage `json:"args"`
	ToolInventoryIssue string          `json:"tool_inventory_issue"`
}

func (c mcpServerConfig) apply(summary *inventory.MCPServerSummary) {
	var args []string
	var values []*string
	if json.Unmarshal(c.Args, &values) == nil && values != nil {
		args = make([]string, 0, len(values))
		for _, arg := range values {
			if arg == nil {
				args = nil
				break
			}
			args = append(args, *arg)
		}
	}
	config := inventory.MCPServerConfiguration{
		Transport: c.Transport, Command: strings.TrimSpace(c.Command), Endpoint: strings.TrimSpace(c.Endpoint), Args: args,
	}
	summary.Configuration = config
	summary.ToolInventoryIssue = c.ToolInventoryIssue
	summary.Transport = config.EffectiveTransport()
	summary.Target = config.Command
	if summary.Target == "" {
		summary.Target = config.Endpoint
	}
}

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
  %[6]s AS config,
  coalesce(bool_or(o.metadata->>'mcp_tools_coverage' = 'listed') FILTER (WHERE %[1]s), false) AS tools_listed,
  count(*) OVER() AS total
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
%[2]s
GROUP BY a.id, a.name, a.observed, a.approved, a.updated_at
%[3]s
ORDER BY endpoint_count DESC, a.name ASC
LIMIT $%[4]d OFFSET $%[5]d`,
		mcpObservedPredicate, where, having, len(args)-1, len(args), fmt.Sprintf(mcpServerConfigAggregate, mcpObservedPredicate))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []inventory.MCPServerSummary
	var total int64
	for rows.Next() {
		var item inventory.MCPServerSummary
		var config mcpServerConfig
		if err := rows.Scan(&item.AssetID, &item.Name, &item.Observed, &item.Approved, &item.UpdatedAt,
			&item.EndpointCount, &item.ProductCount, &item.Products, &item.CoverageCount,
			&config, &item.ToolInventoryListed, &total); err != nil {
			return nil, 0, err
		}
		config.apply(&item)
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
SELECT o.endpoint_id, e.hostname, COALESCE(e.owner_name, ''), COALESCE(e.owner_account, ''),
       e.status, o.agent_product, o.source_scope,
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
		var ownerName, ownerAccount string
		if err := rows.Scan(&item.EndpointID, &item.Hostname, &ownerName, &ownerAccount, &item.EndpointStatus,
			&item.AgentProduct, &item.SourceScope, &item.SourcePath, &item.PermissionState, &item.State,
			&item.LastSeenAt, &total); err != nil {
			return nil, 0, err
		}
		item.EndpointOwner = inventory.NewEndpointOwner(ownerName, ownerAccount)
		out = append(out, item)
	}
	return out, total, rows.Err()
}
