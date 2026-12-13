package postgres

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// 本文件提供 endpoint_inventory_rollups 测试的种子数据和「旧查询」oracle。
// 读模型测试逐字段对比 rollup 读侧与按 observation 明细聚合的原查询。

type rollupFixture struct {
	assetID    string
	assetType  inventory.AssetType
	name       string
	product    string
	scope      string
	key        string
	permission string
	metadata   map[string]any
}

func seedRollupFixture(t *testing.T, store *Store, ctx context.Context, orgID, endpointID string, fx rollupFixture) {
	t.Helper()
	metadata := map[string]any{}
	for k, v := range fx.metadata {
		metadata[k] = v
	}
	name := fx.name
	if name == "" {
		name = fx.key
	}
	err := store.UpsertAssetObservation(ctx, orgID,
		inventory.Asset{ID: fx.assetID, AssetType: fx.assetType, Name: name, AgentProduct: fx.product, Observed: true},
		inventory.AssetVersion{Version: "1.0", ContentHash: "hash-" + fx.assetID, ContentState: "pending_upload"},
		inventory.EndpointAssetObservation{
			EndpointID: endpointID, AgentProduct: fx.product, SourceScope: fx.scope, SourceKey: fx.key,
			SourcePath: "/" + fx.key, PermissionState: fx.permission, Metadata: metadata,
		})
	if err != nil {
		t.Fatalf("UpsertAssetObservation(%s/%s): %v", fx.product, fx.key, err)
	}
}

func retimeRollupObservation(t *testing.T, store *Store, ctx context.Context, endpointID, product, scope, key string, at time.Time) {
	t.Helper()
	if _, err := store.pool.Exec(ctx, `
UPDATE endpoint_asset_observations SET last_seen_at = $1
WHERE endpoint_id = $2 AND agent_product = $3 AND source_scope = $4 AND source_key = $5`,
		at, endpointID, product, scope, key); err != nil {
		t.Fatalf("设置 last_seen_at(%s/%s): %v", product, key, err)
	}
}

// oracleEndpointProducts runs the pre-rollup observation aggregate for one
// endpoint, so tests can compare the rollup read field by field.
func oracleEndpointProducts(t *testing.T, store *Store, ctx context.Context, orgID, endpointID string) []inventory.EndpointProduct {
	t.Helper()
	rows, err := store.pool.Query(ctx, `
SELECT o.agent_product,
       CASE
           WHEN COUNT(DISTINCT o.metadata->>'product_version') FILTER (
               WHERE a.asset_type = 'agent'
                 AND o.state = 'observed'
                 AND (o.permission_state = 'observed' OR o.permission_state = '')
                 AND COALESCE(o.metadata->>'install_evidence', 'true') <> 'false'
                 AND COALESCE(o.metadata->>'install_version_conflict', 'false') <> 'true'
                 AND COALESCE(o.metadata->>'product_version', '') <> ''
           ) = 1 THEN MIN(o.metadata->>'product_version') FILTER (
               WHERE a.asset_type = 'agent'
                 AND o.state = 'observed'
                 AND (o.permission_state = 'observed' OR o.permission_state = '')
                 AND COALESCE(o.metadata->>'install_evidence', 'true') <> 'false'
                 AND COALESCE(o.metadata->>'install_version_conflict', 'false') <> 'true'
                 AND COALESCE(o.metadata->>'product_version', '') <> ''
           )
           ELSE ''
       END AS product_version,
       COALESCE((array_agg(o.metadata->>'adapter_version' ORDER BY o.last_seen_at DESC, o.id DESC)
           FILTER (WHERE a.asset_type = 'agent'
                     AND o.state = 'observed'
                     AND (o.permission_state = 'observed' OR o.permission_state = '')
                     AND COALESCE(o.metadata->>'adapter_version', '') <> ''))[1], '') AS adapter_version,
       COUNT(DISTINCT o.asset_id) FILTER (
           WHERE o.state = 'observed' AND (o.permission_state = 'observed' OR o.permission_state = '')
       ) AS asset_count,
       COUNT(*) FILTER (
           WHERE o.state = 'observed' AND o.permission_state <> 'observed' AND o.permission_state <> ''
       ) AS coverage_count
FROM endpoint_asset_observations o
JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
WHERE o.organization_id = $1 AND o.endpoint_id = $2 AND o.agent_product <> ''
GROUP BY o.agent_product
ORDER BY o.agent_product`, orgID, endpointID)
	if err != nil {
		t.Fatalf("oracle EndpointProducts: %v", err)
	}
	defer rows.Close()
	var out []inventory.EndpointProduct
	for rows.Next() {
		var p inventory.EndpointProduct
		if err := rows.Scan(&p.AgentProduct, &p.ProductVersion, &p.AdapterVersion, &p.AssetCount, &p.CoverageCount); err != nil {
			t.Fatalf("oracle scan: %v", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("oracle rows: %v", err)
	}
	return out
}

type oracleOrgStats struct {
	components     map[string]int
	componentTotal int
	unattributed   int
	products       []string
}

func oracleOrgInventoryStats(t *testing.T, store *Store, ctx context.Context, orgID string) oracleOrgStats {
	t.Helper()
	out := oracleOrgStats{components: map[string]int{}, products: []string{}}

	rows, err := store.pool.Query(ctx, `
SELECT a.asset_type, COUNT(DISTINCT a.id)
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND a.asset_type <> 'agent' AND o.state = 'observed'
  AND (o.permission_state = 'observed' OR o.permission_state = '')
GROUP BY a.asset_type`, orgID)
	if err != nil {
		t.Fatalf("oracle components: %v", err)
	}
	for rows.Next() {
		var assetType string
		var count int
		if err := rows.Scan(&assetType, &count); err != nil {
			t.Fatalf("oracle components scan: %v", err)
		}
		out.components[assetType] = count
		out.componentTotal += count
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("oracle components rows: %v", err)
	}

	if err := store.pool.QueryRow(ctx, `
SELECT COUNT(DISTINCT a.id)
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND a.asset_type <> 'agent' AND o.state = 'observed'
  AND COALESCE(o.agent_product, '') = ''`, orgID).Scan(&out.unattributed); err != nil {
		t.Fatalf("oracle unattributed: %v", err)
	}

	rows, err = store.pool.Query(ctx, `
SELECT DISTINCT o.agent_product
FROM endpoint_asset_observations o
JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
WHERE o.organization_id = $1 AND o.state = 'observed' AND o.agent_product <> ''
  AND a.asset_type = 'agent'
  AND (o.permission_state = 'observed' OR o.permission_state = ''
       OR o.permission_state = 'permission_denied' OR o.permission_state = 'unsupported')
ORDER BY o.agent_product`, orgID)
	if err != nil {
		t.Fatalf("oracle products: %v", err)
	}
	for rows.Next() {
		var product string
		if err := rows.Scan(&product); err != nil {
			t.Fatalf("oracle products scan: %v", err)
		}
		out.products = append(out.products, product)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("oracle products rows: %v", err)
	}
	return out
}

// projectRollups 在读取汇总前排空脏桶：写入路径只标记脏桶，汇总由异步投影器
// 重算，测试必须在断言读模型前显式投影一次。
func projectRollups(t *testing.T, store *Store, ctx context.Context) {
	t.Helper()
	if _, err := store.ProjectInventoryRollups(ctx, 100); err != nil {
		t.Fatalf("ProjectInventoryRollups: %v", err)
	}
}

func assertEndpointProductsMatchOracle(t *testing.T, store *Store, ctx context.Context, orgID, endpointID string) []inventory.EndpointProduct {
	t.Helper()
	projectRollups(t, store, ctx)
	got, err := store.EndpointProducts(ctx, orgID, endpointID)
	if err != nil {
		t.Fatalf("EndpointProducts: %v", err)
	}
	want := oracleEndpointProducts(t, store, ctx, orgID, endpointID)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("EndpointProducts(%s) = %+v\n期望（明细聚合） %+v", endpointID, got, want)
	}
	return got
}

func assertOrgStatsMatchOracle(t *testing.T, store *Store, ctx context.Context, orgID string) inventory.OrgInventoryStats {
	t.Helper()
	projectRollups(t, store, ctx)
	stats, err := store.OrgInventoryStats(ctx, orgID)
	if err != nil {
		t.Fatalf("OrgInventoryStats: %v", err)
	}
	want := oracleOrgInventoryStats(t, store, ctx, orgID)
	if !reflect.DeepEqual(stats.Components, want.components) {
		t.Fatalf("Components = %+v\n期望 %+v", stats.Components, want.components)
	}
	if stats.ComponentTotal != want.componentTotal {
		t.Fatalf("ComponentTotal = %d，期望 %d", stats.ComponentTotal, want.componentTotal)
	}
	if stats.Unattributed != want.unattributed {
		t.Fatalf("Unattributed = %d，期望 %d", stats.Unattributed, want.unattributed)
	}
	if !reflect.DeepEqual(stats.AgentProducts, want.products) {
		t.Fatalf("AgentProducts = %+v，期望 %+v", stats.AgentProducts, want.products)
	}
	return stats
}
