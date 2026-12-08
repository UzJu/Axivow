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

func productFilterWhere(query, endpointID string, args *[]any) string {
	where := `o.organization_id = $1 AND o.agent_product <> '' AND o.state = 'observed'`
	// The product view is the AI Agent view. A product belongs here only when at
	// least one observed Agent asset carries installation evidence (readable, or
	// unreadable permission_denied/unsupported). Configuration, prompt or Skill
	// assets alone mean the product was never detected on the endpoint; a shared
	// AGENTS.md attributed to several adapters must not create product rows.
	// This mirrors observedAgentProducts, which drives the stats card.
	endpointArg := 0
	if endpointID != "" {
		*args = append(*args, endpointID)
		endpointArg = len(*args)
	}
	evidence := `p.organization_id = $1
		AND pa.asset_type = 'agent'
		AND p.state = 'observed'
		AND (p.permission_state = 'observed' OR p.permission_state = ''
		     OR p.permission_state = 'permission_denied'
		     OR p.permission_state = 'unsupported')`
	if endpointArg > 0 {
		evidence += fmt.Sprintf(` AND p.endpoint_id = $%d`, endpointArg)
	}
	where += fmt.Sprintf(` AND o.agent_product IN (
		SELECT p.agent_product
		FROM endpoint_asset_observations p
		JOIN assets pa ON pa.id = p.asset_id AND pa.organization_id = p.organization_id
		WHERE %s)`, evidence)
	if query != "" {
		*args = append(*args, "%"+query+"%")
		pattern := len(*args)
		// Uncorrelated subqueries let the planner hash one asset-name set
		// instead of re-running a correlated EXISTS for every observation row.
		where += fmt.Sprintf(` AND (o.agent_product ILIKE $%d OR o.asset_id IN (
			SELECT qa.id FROM assets qa
			WHERE qa.organization_id = $1 AND qa.name ILIKE $%d))`,
			pattern, pattern)
	}
	if endpointArg > 0 {
		where += fmt.Sprintf(` AND o.agent_product IN (
			SELECT p.agent_product FROM endpoint_asset_observations p
			WHERE p.organization_id = $1 AND p.endpoint_id = $%d)`,
			endpointArg)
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
	// WHERE already restricts to observed rows, so the aggregate FILTERs only
	// need the permission state; repeating state = 'observed' forced the
	// planner to evaluate an extra predicate per row.
	q := fmt.Sprintf(`
SELECT o.agent_product,
       COUNT(DISTINCT o.endpoint_id),
       COUNT(DISTINCT o.asset_id) FILTER (WHERE o.permission_state = 'observed' OR o.permission_state = ''),
       COUNT(*) FILTER (WHERE o.permission_state <> '' AND o.permission_state <> 'observed')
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

	// Versions, component counts, install surfaces and unreadable installs all
	// aggregate the same (assets × observations) rows for this page's products.
	// One GROUPING SETS scan replaces four separate scans; the FILTER conditions
	// preserve each view's original WHERE semantics.
	rows, err := s.pool.Query(ctx, `
SELECT COALESCE(agent_product, ''), COALESCE(asset_type, ''), COALESCE(surface, ''),
       COALESCE(product_version, ''), g_asset_type, g_surface, g_version,
       component_count, agent_count, unreadable_count
FROM (
    SELECT agent_product, asset_type, surface, product_version,
           GROUPING(asset_type)::int AS g_asset_type,
           GROUPING(surface)::int AS g_surface,
           GROUPING(product_version)::int AS g_version,
           COUNT(DISTINCT asset_id) FILTER (
               WHERE asset_type <> 'agent' AND readable) AS component_count,
           COUNT(DISTINCT asset_id) FILTER (
               WHERE asset_type = 'agent' AND readable) AS agent_count,
           COUNT(DISTINCT asset_id) FILTER (
               WHERE asset_type = 'agent' AND state = 'observed'
                 AND permission_state IN ('permission_denied', 'unsupported')) AS unreadable_count
    FROM (
        SELECT o.agent_product, a.asset_type, a.id AS asset_id,
               COALESCE(o.metadata->>'surface', '') AS surface,
               (o.metadata->>'product_version') AS product_version,
               o.state, o.permission_state,
               (o.state = 'observed' AND (o.permission_state = 'observed' OR o.permission_state = '')) AS readable
        FROM assets a
        JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
        WHERE a.organization_id = $1 AND o.agent_product = ANY($2)
    ) scoped
    GROUP BY GROUPING SETS (
        (agent_product, asset_type),
        (agent_product, asset_type, surface),
        (agent_product),
        (agent_product, product_version)
    )
) grouped
ORDER BY agent_product, g_version DESC, product_version`, orgID, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var product, assetType, surface, productVersion string
		var gAssetType, gSurface, gVersion, componentCount, agentCount, unreadableCount int
		if err := rows.Scan(&product, &assetType, &surface, &productVersion,
			&gAssetType, &gSurface, &gVersion, &componentCount, &agentCount, &unreadableCount); err != nil {
			rows.Close()
			return err
		}
		item := index[product]
		if item == nil {
			continue
		}
		switch {
		case gVersion == 0:
			// Version grouping set; empty versions are not reported.
			if productVersion != "" {
				item.Versions = append(item.Versions, productVersion)
			}
		case gAssetType == 0 && gSurface == 1:
			if componentCount > 0 {
				item.Components[assetType] = componentCount
			}
		case gAssetType == 0 && gSurface == 0:
			// Install surfaces are an agent-only view; non-agent groups are
			// covered by the component counts above.
			if assetType == string(inventory.AssetTypeAgent) && agentCount > 0 {
				item.InstallSurfaces[surface] += agentCount
			}
		default:
			item.InstallUnreadable = unreadableCount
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
	// Index the resolved rows by endpoint and asset id so the identity fold is
	// linear instead of rescanning an endpoint's assets for every model row.
	type endpointAssetKey struct{ endpointID, assetID string }
	resolvedByKey := make(map[endpointAssetKey]inventory.EndpointAsset, len(rowsOut))
	for endpointID, assets := range byEndpoint {
		inventory.ResolveModelEndpointAddresses(assets)
		for i := range assets {
			assets[i].AddressClass = inventory.ClassifyEndpointMetadata(assets[i].Metadata)
		}
		inventory.AssignModelEndpointIdentities(assets)
		for _, asset := range assets {
			key := endpointAssetKey{endpointID: endpointID, assetID: asset.AssetID}
			if _, exists := resolvedByKey[key]; !exists {
				resolvedByKey[key] = asset
			}
		}
	}

	out := map[string]*modelAgg{}
	seen := map[string]map[string]bool{}
	classes := map[string]map[string]inventory.EndpointAddressClass{}
	for _, row := range rowsOut {
		product := row.product
		if product == "" {
			continue
		}
		// Use the resolved row so declarations and provider configs share one
		// identity.
		resolved := resolvedByKey[endpointAssetKey{endpointID: row.endpointID, assetID: row.asset.AssetID}]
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
