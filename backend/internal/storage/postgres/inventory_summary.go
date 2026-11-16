package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// modelStatsScanLimit bounds the model observations scanned to compute
// address-class stats in Go. It mirrors the model usage console limit; model
// endpoints are far fewer than terminals, so the cap is not expected to bind.
const modelStatsScanLimit = 10000

// productRiskAssetLimit caps the risk-bearing asset ids carried per product.
// The console joins the permission-gated risk read model with them.
const productRiskAssetLimit = 200

func (s *Store) EndpointInventorySummaries(ctx context.Context, orgID string, endpointIDs []string) ([]inventory.EndpointInventorySummary, error) {
	out := make([]inventory.EndpointInventorySummary, 0, len(endpointIDs))
	for _, endpointID := range endpointIDs {
		assets, err := s.EndpointAssets(ctx, orgID, endpointID, "")
		if err != nil {
			return nil, err
		}
		coverage, err := s.EndpointCoverage(ctx, orgID, endpointID, "")
		if err != nil {
			return nil, err
		}
		scopes, err := s.ListDiscoveryScopes(ctx, orgID, endpointID)
		if err != nil {
			return nil, err
		}
		if assets == nil {
			assets = []inventory.EndpointAsset{}
		}
		if coverage == nil {
			coverage = []inventory.EndpointAsset{}
		}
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

	if err := s.pool.QueryRow(ctx, `
SELECT COUNT(DISTINCT a.id)
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND a.asset_type <> 'agent' AND o.state = 'observed'
  AND COALESCE(o.agent_product, '') = ''`, orgID).Scan(&stats.Unattributed); err != nil {
		return stats, err
	}

	rows, err = s.pool.Query(ctx, `
SELECT a.asset_type, COUNT(DISTINCT a.id)
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND a.asset_type <> 'agent' AND o.state = 'observed'
  AND (o.permission_state = 'observed' OR o.permission_state = '')
GROUP BY a.asset_type`, orgID)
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
	rows, err := s.pool.Query(ctx, `
SELECT DISTINCT agent_product FROM endpoint_asset_observations
WHERE organization_id = $1 AND state = 'observed' AND agent_product <> ''
ORDER BY agent_product`, orgID)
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

func productFilterWhere(query, endpointID string, args *[]any) string {
	where := `o.organization_id = $1 AND o.agent_product <> '' AND o.state = 'observed'`
	if query != "" {
		*args = append(*args, "%"+query+"%")
		pattern := len(*args)
		where += fmt.Sprintf(` AND (o.agent_product ILIKE $%d OR EXISTS (
			SELECT 1 FROM assets qa WHERE qa.id = o.asset_id AND qa.organization_id = o.organization_id AND qa.name ILIKE $%d))`,
			pattern, pattern)
	}
	if endpointID != "" {
		*args = append(*args, endpointID)
		where += fmt.Sprintf(` AND EXISTS (
			SELECT 1 FROM endpoint_asset_observations p
			WHERE p.organization_id = o.organization_id AND p.agent_product = o.agent_product AND p.endpoint_id = $%d)`,
			len(*args))
	}
	return where
}

func (s *Store) ListProductSummaries(ctx context.Context, orgID, cursor string, limit int, query, endpointID string) ([]inventory.ProductSummary, string, error) {
	if limit <= 0 {
		limit = 20
	}
	args := []any{orgID}
	where := productFilterWhere(query, endpointID, &args)
	if cursor != "" {
		args = append(args, cursor)
		where += fmt.Sprintf(` AND o.agent_product > $%d`, len(args))
	}
	args = append(args, limit+1)
	q := fmt.Sprintf(`
SELECT o.agent_product,
       COUNT(DISTINCT o.endpoint_id),
       COUNT(DISTINCT o.asset_id) FILTER (WHERE o.state = 'observed' AND (o.permission_state = 'observed' OR o.permission_state = '')),
       COUNT(*) FILTER (WHERE o.state = 'observed' AND o.permission_state <> '' AND o.permission_state <> 'observed')
FROM endpoint_asset_observations o
WHERE %s
GROUP BY o.agent_product
ORDER BY o.agent_product ASC
LIMIT $%d`, where, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	var products []inventory.ProductSummary
	for rows.Next() {
		var item inventory.ProductSummary
		if err := rows.Scan(&item.AgentProduct, &item.EndpointCount, &item.AssetCount, &item.CoverageCount); err != nil {
			rows.Close()
			return nil, "", err
		}
		products = append(products, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(products) > limit {
		products = products[:limit]
		next = products[limit-1].AgentProduct
	}
	if err := s.fillProductDetails(ctx, orgID, products); err != nil {
		return nil, "", err
	}
	return products, next, nil
}

func (s *Store) CountProductSummaries(ctx context.Context, orgID, query, endpointID string) (int, error) {
	args := []any{orgID}
	where := productFilterWhere(query, endpointID, &args)
	var total int
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(DISTINCT o.agent_product) FROM endpoint_asset_observations o WHERE `+where,
		args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

// fillProductDetails adds versions, component counts, model stats and risk
// asset ids for the products on this page. All queries are scoped to the page
// so cost stays proportional to what the console renders.
func (s *Store) fillProductDetails(ctx context.Context, orgID string, products []inventory.ProductSummary) error {
	if len(products) == 0 {
		return nil
	}
	ids := make([]string, len(products))
	index := make(map[string]*inventory.ProductSummary, len(products))
	for i := range products {
		products[i].Components = map[string]int{}
		products[i].InstallSurfaces = map[string]int{}
		products[i].ModelClasses = map[string]int{}
		products[i].Versions = []string{}
		products[i].RiskAssetIDs = []string{}
		ids[i] = products[i].AgentProduct
		index[products[i].AgentProduct] = &products[i]
	}

	rows, err := s.pool.Query(ctx, `
SELECT o.agent_product, o.metadata->>'product_version'
FROM endpoint_asset_observations o
WHERE o.organization_id = $1 AND o.agent_product = ANY($2)
  AND COALESCE(o.metadata->>'product_version', '') <> ''
GROUP BY o.agent_product, o.metadata->>'product_version'
ORDER BY o.agent_product, o.metadata->>'product_version'`, orgID, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var product, version string
		if err := rows.Scan(&product, &version); err != nil {
			rows.Close()
			return err
		}
		if item := index[product]; item != nil {
			item.Versions = append(item.Versions, version)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	rows, err = s.pool.Query(ctx, `
SELECT o.agent_product, a.asset_type, COUNT(DISTINCT a.id)
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND o.agent_product = ANY($2) AND a.asset_type <> 'agent'
  AND o.state = 'observed' AND (o.permission_state = 'observed' OR o.permission_state = '')
GROUP BY o.agent_product, a.asset_type`, orgID, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var product, assetType string
		var count int
		if err := rows.Scan(&product, &assetType, &count); err != nil {
			rows.Close()
			return err
		}
		if item := index[product]; item != nil {
			item.Components[assetType] = count
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	rows, err = s.pool.Query(ctx, `
SELECT o.agent_product, COALESCE(o.metadata->>'surface', ''), COUNT(DISTINCT a.id)
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND o.agent_product = ANY($2) AND a.asset_type = 'agent'
  AND o.state = 'observed' AND (o.permission_state = 'observed' OR o.permission_state = '')
GROUP BY o.agent_product, COALESCE(o.metadata->>'surface', '')`, orgID, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var product, surface string
		var count int
		if err := rows.Scan(&product, &surface, &count); err != nil {
			rows.Close()
			return err
		}
		if item := index[product]; item != nil {
			item.InstallSurfaces[surface] += count
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	rows, err = s.pool.Query(ctx, `
SELECT o.agent_product, COUNT(DISTINCT a.id)
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND o.agent_product = ANY($2) AND a.asset_type = 'agent'
  AND o.state = 'observed' AND o.permission_state IN ('permission_denied', 'unsupported')
GROUP BY o.agent_product`, orgID, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var product string
		var count int
		if err := rows.Scan(&product, &count); err != nil {
			rows.Close()
			return err
		}
		if item := index[product]; item != nil {
			item.InstallUnreadable = count
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	rows, err = s.pool.Query(ctx, `
SELECT agent_product, asset_id, rn FROM (
  SELECT o.agent_product, a.id AS asset_id,
         ROW_NUMBER() OVER (PARTITION BY o.agent_product ORDER BY a.id) AS rn
  FROM assets a
  JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
  WHERE a.organization_id = $1 AND o.agent_product = ANY($2)
    AND a.asset_type IN ('skill', 'mcp_server')
    AND o.state = 'observed' AND (o.permission_state = 'observed' OR o.permission_state = '')
  GROUP BY o.agent_product, a.id
) ranked
WHERE rn <= $3
ORDER BY agent_product, asset_id`, orgID, ids, productRiskAssetLimit+1)
	if err != nil {
		return err
	}
	for rows.Next() {
		var product, assetID string
		var rank int
		if err := rows.Scan(&product, &assetID, &rank); err != nil {
			rows.Close()
			return err
		}
		item := index[product]
		if item == nil {
			continue
		}
		if rank > productRiskAssetLimit {
			item.RiskIDsTruncated = true
			continue
		}
		item.RiskAssetIDs = append(item.RiskAssetIDs, assetID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	modelStats, err := s.productModelStats(ctx, orgID, ids)
	if err != nil {
		return err
	}
	for product, stats := range modelStats {
		item := index[product]
		if item == nil {
			continue
		}
		item.ModelTotal = stats.totalCount
		item.ModelRelay = stats.relayCount
		item.ModelClasses = stats.classes
	}
	return nil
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

// modelAgg aggregates one product's model identities by address class. An
// identity seen through several endpoints counts once, preferring any class
// over "unknown", matching the console read model.
type modelAgg struct {
	classes    map[string]int
	totalCount int
	relayCount int
}

type modelAggregateSet map[string]*modelAgg

func (a modelAggregateSet) total() (int, int, map[string]int) {
	classes := map[string]int{}
	total := 0
	relay := 0
	for _, item := range a {
		total += item.totalCount
		relay += item.relayCount
		for class, count := range item.classes {
			classes[class] += count
		}
	}
	return total, relay, classes
}

func (s *Store) productModelStats(ctx context.Context, orgID string, products []string) (modelAggregateSet, error) {
	args := []any{orgID}
	where := `a.organization_id = $1 AND a.asset_type = 'model_endpoint'
  AND o.state = 'observed' AND (o.permission_state = 'observed' OR o.permission_state = '')`
	if len(products) > 0 {
		args = append(args, products)
		where += fmt.Sprintf(` AND o.agent_product = ANY($%d)`, len(args))
	}
	// Scan is bounded; the console query is per organization and model
	// observations are far fewer than terminals.
	rows, err := s.pool.Query(ctx, `
SELECT o.endpoint_id, COALESCE(o.agent_product, ''), o.source_scope,
       COALESCE(o.source_key, ''), COALESCE(a.name, ''), a.id, o.metadata
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE `+where+`
ORDER BY o.endpoint_id
LIMIT `+strconv.Itoa(modelStatsScanLimit), args...)
	if err != nil {
		return nil, err
	}
	type modelRow struct {
		endpointID string
		product    string
		asset      inventory.EndpointAsset
	}
	var rowsOut []modelRow
	for rows.Next() {
		var endpointID, product, scope, key, name, assetID string
		var metadata []byte
		if err := rows.Scan(&endpointID, &product, &scope, &key, &name, &assetID, &metadata); err != nil {
			rows.Close()
			return nil, err
		}
		row := modelRow{
			endpointID: endpointID,
			product:    product,
			asset: inventory.EndpointAsset{
				AssetID:      assetID,
				AssetType:    inventory.AssetTypeModelEndpoint,
				Name:         name,
				AgentProduct: product,
				SourceScope:  scope,
				SourceKey:    key,
			},
		}
		if len(metadata) > 0 {
			_ = json.Unmarshal(metadata, &row.asset.Metadata)
		}
		row.asset.AddressClass = inventory.ClassifyEndpointMetadata(row.asset.Metadata)
		rowsOut = append(rowsOut, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	byEndpoint := map[string][]inventory.EndpointAsset{}
	for _, row := range rowsOut {
		byEndpoint[row.endpointID] = append(byEndpoint[row.endpointID], row.asset)
	}
	for endpointID, assets := range byEndpoint {
		inventory.ResolveModelEndpointAddresses(assets)
		for i := range assets {
			assets[i].AddressClass = inventory.ClassifyEndpointMetadata(assets[i].Metadata)
		}
		inventory.AssignModelEndpointIdentities(assets)
		byEndpoint[endpointID] = assets
	}

	out := map[string]*modelAgg{}
	seen := map[string]map[string]bool{}
	classes := map[string]map[string]inventory.EndpointAddressClass{}
	for _, row := range rowsOut {
		product := row.product
		if product == "" {
			continue
		}
		// Re-read the resolved assets for this endpoint so declarations and
		// provider configs share one identity.
		var resolved inventory.EndpointAsset
		for _, asset := range byEndpoint[row.endpointID] {
			if asset.AssetID == row.asset.AssetID {
				resolved = asset
				break
			}
		}
		identity := resolved.ModelIdentity
		if identity == "" {
			identity = "id:" + resolved.AssetID
		}
		if seen[product] == nil {
			seen[product] = map[string]bool{}
			classes[product] = map[string]inventory.EndpointAddressClass{}
		}
		class := resolved.AddressClass
		if !seen[product][identity] {
			seen[product][identity] = true
			classes[product][identity] = class
		} else if classes[product][identity] == inventory.EndpointClassUnknown {
			classes[product][identity] = class
		}
	}
	for product, identities := range classes {
		agg := &modelAgg{classes: map[string]int{}}
		for _, class := range identities {
			agg.totalCount++
			agg.classes[string(class)]++
			if class == inventory.EndpointClassRelay {
				agg.relayCount++
			}
		}
		out[product] = agg
	}
	return out, nil
}
