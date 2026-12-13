package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// endpointInventoryAssetsQuery loads both positive identifications and coverage
// gaps for a batch of endpoints in one scan. The permission test is returned as
// a column so the caller can split the two views in Go; the WHERE clause is the
// union of endpointAssetsPositiveWhere and endpointAssetsCoverageWhere.
const endpointInventoryAssetsQuery = `
SELECT o.endpoint_id, a.id, a.asset_type, a.name,
       COALESCE(NULLIF(o.agent_product, ''), a.agent_product),
       o.source_scope, o.source_key, o.source_path,
       o.permission_state, o.state, o.metadata,
       COALESCE(v.version, ''), COALESCE(v.content_hash, ''), o.last_seen_at,
       (o.permission_state = 'observed' OR o.permission_state = '') AS positive
FROM endpoint_asset_observations o
JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
LEFT JOIN asset_versions v ON v.id = o.asset_version_id
WHERE o.organization_id = $1 AND o.endpoint_id = ANY($2::uuid[]) AND o.state = 'observed'
ORDER BY o.endpoint_id, a.asset_type, a.name, o.source_scope, o.source_key`

const endpointInventoryScopesQuery = `
SELECT endpoint_id, agent_product, scope_key, kind, path, complete, outcome, asset_count, reason, observed_at
FROM endpoint_discovery_scopes
WHERE organization_id = $1 AND endpoint_id = ANY($2::uuid[])
ORDER BY endpoint_id, kind ASC, path ASC, agent_product ASC`

// EndpointInventorySummaries returns the console's endpoint-list inventory in a
// constant number of queries: one scan for every endpoint's assets and coverage
// gaps, and one for discovery scopes. It replaces the former per-endpoint loop
// that issued three full inventory queries per row (up to 200x N+1).
//
// This function returns per-asset detail lists only, read through the existing
// observation indexes; per-product aggregate counts and versions are served
// from endpoint_inventory_rollups by EndpointProducts.
func (s *Store) EndpointInventorySummaries(ctx context.Context, orgID string, endpointIDs []string) ([]inventory.EndpointInventorySummary, error) {
	out := make([]inventory.EndpointInventorySummary, 0, len(endpointIDs))
	if len(endpointIDs) == 0 {
		return out, nil
	}
	assetsByID := make(map[string][]inventory.EndpointAsset, len(endpointIDs))
	coverageByID := make(map[string][]inventory.EndpointAsset, len(endpointIDs))
	scopesByID := make(map[string][]inventory.DiscoveryScope, len(endpointIDs))

	rows, err := s.pool.Query(ctx, endpointInventoryAssetsQuery, orgID, endpointIDs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var endpointID string
		var asset inventory.EndpointAsset
		var metadata []byte
		var positive bool
		if err := rows.Scan(&endpointID, &asset.AssetID, &asset.AssetType, &asset.Name, &asset.AgentProduct,
			&asset.SourceScope, &asset.SourceKey, &asset.SourcePath, &asset.PermissionState, &asset.State,
			&metadata, &asset.Version, &asset.ContentHash, &asset.ObservedAt, &positive); err != nil {
			rows.Close()
			return nil, err
		}
		if len(metadata) > 0 {
			_ = json.Unmarshal(metadata, &asset.Metadata)
		}
		if positive {
			assetsByID[endpointID] = append(assetsByID[endpointID], asset)
		} else {
			coverageByID[endpointID] = append(coverageByID[endpointID], asset)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, endpointInventoryScopesQuery, orgID, endpointIDs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var endpointID string
		var scope inventory.DiscoveryScope
		if err := rows.Scan(&endpointID, &scope.AgentProduct, &scope.ScopeKey, &scope.Kind, &scope.Path,
			&scope.Complete, &scope.Outcome, &scope.AssetCount, &scope.Reason, &scope.ObservedAt); err != nil {
			rows.Close()
			return nil, err
		}
		scopesByID[endpointID] = append(scopesByID[endpointID], scope)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, endpointID := range endpointIDs {
		assets := assetsByID[endpointID]
		if assets == nil {
			assets = []inventory.EndpointAsset{}
		}
		coverage := coverageByID[endpointID]
		if coverage == nil {
			coverage = []inventory.EndpointAsset{}
		}
		scopes := scopesByID[endpointID]
		if scopes == nil {
			scopes = []inventory.DiscoveryScope{}
		}
		inventory.ResolveModelEndpointAddresses(assets)
		inventory.AssignModelEndpointIdentities(assets)
		for i := range assets {
			if assets[i].AssetType == inventory.AssetTypeModelEndpoint {
				assets[i].AddressClass = inventory.ClassifyEndpointMetadata(assets[i].Metadata)
			}
		}
		out = append(out, inventory.EndpointInventorySummary{
			EndpointID: endpointID,
			Assets:     assets,
			Coverage:   coverage,
			Scopes:     scopes,
		})
	}
	return out, nil
}

func (s *Store) OrgInventoryStats(ctx context.Context, orgID string) (inventory.OrgInventoryStats, error) {
	stats := inventory.OrgInventoryStats{
		StatusCounts:  map[string]int{},
		Components:    map[string]int{},
		ModelClasses:  map[string]int{},
		AgentProducts: []string{},
	}

	rows, err := s.pool.Query(ctx,
		`SELECT status, COUNT(*) FROM endpoints WHERE organization_id = $1 GROUP BY status`, orgID)
	if err != nil {
		return stats, err
	}
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			rows.Close()
			return stats, err
		}
		stats.StatusCounts[status] = count
		stats.Endpoints += count
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return stats, err
	}

	// Component totals are the distinct assets with at least one positive
	// (state=observed and readable) observation, excluding agent installs. The
	// rollup keeps each bucket's positive asset id set; the distinct union
	// preserves the old organization-wide COUNT(DISTINCT a.id) semantics even
	// when the same asset is observed on several endpoints. Types that only
	// have coverage gaps are absent, like the old filtered GROUP BY.
	rows, err = s.pool.Query(ctx, `
SELECT t.key AS asset_type, COUNT(DISTINCT x.value) AS component_count
FROM endpoint_inventory_rollups r
CROSS JOIN LATERAL jsonb_each(COALESCE(r.assets_by_type -> 'positive', '{}'::jsonb)) t
CROSS JOIN LATERAL jsonb_array_elements_text(t.value) x
WHERE r.organization_id = $1 AND t.key <> 'agent'
GROUP BY t.key`, orgID)
	if err != nil {
		return stats, err
	}
	for rows.Next() {
		var assetType string
		var count int
		if err := rows.Scan(&assetType, &count); err != nil {
			rows.Close()
			return stats, err
		}
		stats.Components[assetType] = count
		stats.ComponentTotal += count
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return stats, err
	}

	// Unattributed counts distinct non-agent assets on observations that never
	// reported a product. Coverage gaps count here too, like the old query;
	// only the empty-product bucket contributes.
	if err := s.pool.QueryRow(ctx, `
SELECT COUNT(DISTINCT x.value)
FROM endpoint_inventory_rollups r
CROSS JOIN LATERAL jsonb_each(r.assets_by_type) section
CROSS JOIN LATERAL jsonb_each(section.value) t
CROSS JOIN LATERAL jsonb_array_elements_text(t.value) x
WHERE r.organization_id = $1 AND r.agent_product = '' AND t.key <> 'agent'`, orgID).Scan(&stats.Unattributed); err != nil {
		return stats, err
	}

	products, err := s.observedAgentProducts(ctx, orgID)
	if err != nil {
		return stats, err
	}
	stats.AgentProducts = products

	modelStats, err := s.productModelStats(ctx, orgID, nil)
	if err != nil {
		return stats, err
	}
	stats.ModelTotal, stats.ModelRelay, stats.ModelClasses = modelStats.total()
	return stats, nil
}

func (s *Store) observedAgentProducts(ctx context.Context, orgID string) ([]string, error) {
	// A product is an AI Agent product only when at least one observed Agent
	// asset carries installation evidence. A not_found placeholder is absence
	// evidence (antigravity and deepseek-harness emit one per install surface),
	// and prompt/config assets alone mean the product was never detected on the
	// endpoint. This mirrors productFilterWhere so the product list and the
	// stats card agree.
	//
	// Candidate products come from the rollup buckets (bounded by endpoints ×
	// products), and the permission-state check runs through the observation
	// index per product. The rollup itself cannot decide this rule: its
	// positive/coverage buckets drop the permission state that separates
	// not_found from unreadable installs.
	rows, err := s.pool.Query(ctx, `
SELECT r.agent_product
FROM (
    SELECT DISTINCT agent_product FROM endpoint_inventory_rollups
    WHERE organization_id = $1 AND agent_product <> ''
) r
WHERE EXISTS (
    SELECT 1
    FROM endpoint_asset_observations o
    JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
    WHERE o.organization_id = $1 AND o.agent_product = r.agent_product
      AND o.state = 'observed' AND a.asset_type = 'agent'
      AND (o.permission_state = 'observed' OR o.permission_state = ''
           OR o.permission_state = 'permission_denied' OR o.permission_state = 'unsupported')
)
ORDER BY r.agent_product`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var product string
		if err := rows.Scan(&product); err != nil {
			return nil, err
		}
		out = append(out, product)
	}
	return out, rows.Err()
}

// ListUnattributedAssets pages components that have no reported agent_product.
// It keeps the console's "未归属组件" governance view without loading every
// endpoint inventory.
func (s *Store) ListUnattributedAssets(ctx context.Context, orgID, cursor string, limit int) ([]inventory.EndpointAsset, string, error) {
	if limit <= 0 {
		limit = 20
	}
	args := []any{orgID}
	where := `a.organization_id = $1 AND a.asset_type <> 'agent' AND COALESCE(o.agent_product, '') = ''`
	if cursor != "" {
		args = append(args, cursor)
		where += fmt.Sprintf(` AND a.id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q := fmt.Sprintf(`
SELECT a.id, a.asset_type, a.name, COALESCE(o.agent_product, ''), o.source_scope,
       o.source_key, o.source_path, o.permission_state, o.state, o.metadata
FROM assets a
JOIN LATERAL (
  SELECT o.* FROM endpoint_asset_observations o
  WHERE o.organization_id = a.organization_id AND o.asset_id = a.id AND o.state = 'observed'
  ORDER BY o.last_seen_at DESC, o.id DESC
  LIMIT 1
) o ON true
WHERE %s
ORDER BY a.id ASC
LIMIT $%d`, where, len(args))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []inventory.EndpointAsset
	for rows.Next() {
		var asset inventory.EndpointAsset
		var metadata []byte
		if err := rows.Scan(&asset.AssetID, &asset.AssetType, &asset.Name, &asset.AgentProduct,
			&asset.SourceScope, &asset.SourceKey, &asset.SourcePath, &asset.PermissionState,
			&asset.State, &metadata); err != nil {
			return nil, "", err
		}
		if len(metadata) > 0 {
			_ = json.Unmarshal(metadata, &asset.Metadata)
		}
		out = append(out, asset)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].AssetID
	}
	return out, next, nil
}
