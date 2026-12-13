package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// 本文件验证 endpoint_inventory_rollups 读模型：写入路径在同一事务内重算桶，
// 读侧（EndpointProducts / OrgInventoryStats）只读汇总表，且结果与旧的
// observation 明细聚合逐字段一致。种子数据与 oracle 在
// inventory_rollup_testutil_test.go。

func TestEndpointProductsReadsRollupWithTombstone(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	host := newAssetTestEndpoint(t, store, ctx, orgID, "rollup-products-host")

	// 同一资产两个 source key：asset_count 必须按资产去重。
	seedRollupFixture(t, store, ctx, orgID, host, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000701", assetType: inventory.AssetTypeSkill,
		product: "claude-code", scope: "user-settings", key: "skill-a", permission: "observed",
	})
	seedRollupFixture(t, store, ctx, orgID, host, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000701", assetType: inventory.AssetTypeSkill,
		product: "claude-code", scope: "project", key: "skill-a-copy", permission: "observed",
	})
	// 当前覆盖缺口。
	seedRollupFixture(t, store, ctx, orgID, host, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000702", assetType: inventory.AssetTypeSkill,
		product: "claude-code", scope: "user-settings", key: "skill-missing", permission: "not_found",
	})
	// 无产品归属的旧 Agent 观测不得出现在产品视图里。
	seedRollupFixture(t, store, ctx, orgID, host, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000703", assetType: inventory.AssetTypeSkill,
		scope: "legacy", key: "legacy-skill", permission: "observed",
	})
	// 同一资产又被另一个产品观测：产品归属按桶隔离，不能互相覆盖。
	seedRollupFixture(t, store, ctx, orgID, host, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000701", assetType: inventory.AssetTypeSkill,
		product: "codex", scope: "user-settings", key: "skill-a", permission: "observed",
	})

	products := assertEndpointProductsMatchOracle(t, store, ctx, orgID, host)
	if len(products) != 2 {
		t.Fatalf("products = %+v，期望 claude-code 与 codex（空产品被排除）", products)
	}
	if products[0].AgentProduct != "claude-code" || products[0].AssetCount != 1 || products[0].CoverageCount != 1 {
		t.Fatalf("claude-code = %+v，期望 asset_count=1 coverage_count=1", products[0])
	}
	if products[1].AgentProduct != "codex" || products[1].AssetCount != 1 || products[1].CoverageCount != 0 {
		t.Fatalf("codex = %+v，期望 asset_count=1 coverage_count=0", products[1])
	}

	// 完整快照只看到 skill-a（不含 project 的副本）：副本被墓碑移除，
	// 但 asset_count 仍是 1（skill-a 仍有效）。汇总必须与明细一致。
	if err := store.TombstoneAbsentObservations(ctx, orgID, host, "claude-code", "project", []string{}); err != nil {
		t.Fatalf("TombstoneAbsentObservations(project): %v", err)
	}
	products = assertEndpointProductsMatchOracle(t, store, ctx, orgID, host)
	if products[0].AssetCount != 1 {
		t.Fatalf("墓碑后 product = %+v，期望 asset_count=1", products[0])
	}

	// 移除 scope 内全部观测后，成功识别数归零；另一个产品的桶不受影响。
	if err := store.TombstoneAbsentObservations(ctx, orgID, host, "claude-code", "user-settings", []string{}); err != nil {
		t.Fatalf("TombstoneAbsentObservations(user-settings): %v", err)
	}
	products = assertEndpointProductsMatchOracle(t, store, ctx, orgID, host)
	if products[0].AssetCount != 0 || products[0].CoverageCount != 0 {
		t.Fatalf("全部墓碑后 product = %+v，期望 0/0", products[0])
	}
	if products[1].AgentProduct != "codex" || products[1].AssetCount != 1 {
		t.Fatalf("codex 桶被其他产品的墓碑影响: %+v", products[1])
	}
}

func TestEndpointProductsRollupVersionRules(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	host := newAssetTestEndpoint(t, store, ctx, orgID, "rollup-version-host")

	now := time.Now().UTC()
	// 旧安装：更早看到，版本 1.9.0。
	seedRollupFixture(t, store, ctx, orgID, host, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000711", assetType: inventory.AssetTypeAgent,
		product: "claude-code", scope: "installations", key: "install-old", permission: "observed",
		metadata: map[string]any{"product_version": "1.9.0", "adapter_version": "0.8.0"},
	})
	retimeRollupObservation(t, store, ctx, host, "claude-code", "installations", "install-old", now.Add(-48*time.Hour))
	// 组件行携带更大的版本串且更晚看到，但不得成为产品版本；这次 upsert
	// 同时触发同桶重算，让上面的 last_seen_at 生效。
	seedRollupFixture(t, store, ctx, orgID, host, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000712", assetType: inventory.AssetTypeSkill,
		product: "claude-code", scope: "user-settings", key: "skill-versioned", permission: "observed",
		metadata: map[string]any{"product_version": "9.9.9", "adapter_version": "9.9.9"},
	})
	// 当前安装：版本 1.10.0。
	seedRollupFixture(t, store, ctx, orgID, host, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000713", assetType: inventory.AssetTypeAgent,
		product: "claude-code", scope: "installations", key: "install-new", permission: "observed",
		metadata: map[string]any{"product_version": "1.10.0", "adapter_version": "0.9.0"},
	})
	// 已被墓碑的安装版本更大、时间更晚，也不能胜出。
	seedRollupFixture(t, store, ctx, orgID, host, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000714", assetType: inventory.AssetTypeAgent,
		product: "claude-code", scope: "installations", key: "install-removed", permission: "observed",
		metadata: map[string]any{"product_version": "9.9.9", "adapter_version": "9.9.9"},
	})
	retimeRollupObservation(t, store, ctx, host, "claude-code", "installations", "install-removed", now.Add(2*time.Hour))
	if err := store.TombstoneAbsentObservations(ctx, orgID, host, "claude-code", "installations", []string{"install-old", "install-new"}); err != nil {
		t.Fatalf("TombstoneAbsentObservations(installations): %v", err)
	}

	products := assertEndpointProductsMatchOracle(t, store, ctx, orgID, host)
	if len(products) != 1 {
		t.Fatalf("products = %+v，期望 1 个", products)
	}
	got := products[0]
	// 两个有效安装版本（1.9.0 / 1.10.0）并存时标量版本必须为空串，前端
	// 回退到逐安装路径的版本列表；adapter_version 仍取最新。
	want := inventory.EndpointProduct{
		AgentProduct: "claude-code", ProductVersion: "", AdapterVersion: "0.9.0",
		AssetCount: 3, CoverageCount: 0,
	}
	if got.AgentProduct != want.AgentProduct || got.ProductVersion != want.ProductVersion ||
		got.AdapterVersion != want.AdapterVersion || got.AssetCount != want.AssetCount ||
		got.CoverageCount != want.CoverageCount {
		t.Fatalf("product = %+v，期望 %+v", got, want)
	}
}

func TestOrgInventoryStatsReadsRollup(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	hostA := newAssetTestEndpoint(t, store, ctx, orgID, "rollup-stats-a")
	hostB := newAssetTestEndpoint(t, store, ctx, orgID, "rollup-stats-b")

	// 同一资产出现在两个端点上：组织级组件数只能计一次。
	sharedID := "00000000-0000-4000-8000-000000000721"
	seedRollupFixture(t, store, ctx, orgID, hostA, rollupFixture{
		assetID: sharedID, assetType: inventory.AssetTypeSkill, product: "claude-code",
		scope: "user-settings", key: "shared-skill", permission: "observed",
	})
	seedRollupFixture(t, store, ctx, orgID, hostB, rollupFixture{
		assetID: sharedID, assetType: inventory.AssetTypeSkill, product: "codex",
		scope: "user-settings", key: "shared-skill", permission: "observed",
	})
	// 覆盖缺口：不计入组件数，也不计入未归属。
	seedRollupFixture(t, store, ctx, orgID, hostA, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000722", assetType: inventory.AssetTypeSkill,
		product: "claude-code", scope: "user-settings", key: "skill-missing", permission: "permission_denied",
	})
	// 只有覆盖缺口的类型：旧查询不产生该类型，读模型必须保持一致。
	seedRollupFixture(t, store, ctx, orgID, hostA, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000723", assetType: inventory.AssetTypeMCPServer,
		product: "claude-code", scope: "mcp", key: "mcp-missing", permission: "not_found",
	})
	// 无产品归属的组件：计入未归属，不计入产品列表。
	seedRollupFixture(t, store, ctx, orgID, hostB, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000724", assetType: inventory.AssetTypeSkill,
		scope: "legacy", key: "legacy-skill", permission: "observed",
	})
	// agent 安装不计入组件。
	seedRollupFixture(t, store, ctx, orgID, hostB, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000725", assetType: inventory.AssetTypeAgent,
		product: "codex", scope: "installations", key: "install", permission: "observed",
	})
	// 两个产品都有安装证据；产品统计只认有 agent 资产的桶。
	seedRollupFixture(t, store, ctx, orgID, hostA, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000726", assetType: inventory.AssetTypeAgent,
		product: "claude-code", scope: "installations", key: "install", permission: "observed",
	})

	stats := assertOrgStatsMatchOracle(t, store, ctx, orgID)
	if stats.Components["skill"] != 2 {
		t.Fatalf("skill 组件数 = %d，期望 2（跨端点共享资产去重）", stats.Components["skill"])
	}
	if count, ok := stats.Components["mcp_server"]; ok {
		t.Fatalf("mcp_server 组件 = %d，期望不存在（仅有覆盖缺口的类型不进入组件统计）", count)
	}
	if stats.Unattributed != 1 {
		t.Fatalf("Unattributed = %d，期望 1", stats.Unattributed)
	}
	if !reflect.DeepEqual(stats.AgentProducts, []string{"claude-code", "codex"}) {
		t.Fatalf("AgentProducts = %v", stats.AgentProducts)
	}

	// 移除 codex 桶里的全部观测后，codex 不再算作已观测产品。
	for _, scope := range []string{"installations", "user-settings"} {
		if err := store.TombstoneAbsentObservations(ctx, orgID, hostB, "codex", scope, []string{}); err != nil {
			t.Fatalf("TombstoneAbsentObservations(%s): %v", scope, err)
		}
	}
	stats = assertOrgStatsMatchOracle(t, store, ctx, orgID)
	if !reflect.DeepEqual(stats.AgentProducts, []string{"claude-code"}) {
		t.Fatalf("墓碑后 AgentProducts = %v，期望只剩 claude-code", stats.AgentProducts)
	}
}

func TestInventoryRollupCrossOrganizationIsolation(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := "00000000-0000-4000-8000-000000000001"
	orgB := "00000000-0000-4000-8000-000000000002"
	bootstrapOrg(ctx, t, store, orgA, "org-a", "admin-a")
	bootstrapOrg(ctx, t, store, orgB, "org-b", "admin-b")
	hostA := newAssetTestEndpoint(t, store, ctx, orgA, "rollup-org-a-host")
	hostB := newAssetTestEndpoint(t, store, ctx, orgB, "rollup-org-b-host")

	// 两个组织各自写入资产；同一资产 ID 不能跨组织复用（写入路径会以
	// cross-tenant 冲突拒绝），这里验证统计与读模型完全按组织隔离。
	seedRollupFixture(t, store, ctx, orgA, hostA, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000731", assetType: inventory.AssetTypeSkill, product: "claude-code",
		scope: "user-settings", key: "skill", permission: "observed",
	})
	seedRollupFixture(t, store, ctx, orgA, hostA, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000734", assetType: inventory.AssetTypeAgent, product: "claude-code",
		scope: "installations", key: "install", permission: "observed",
	})
	seedRollupFixture(t, store, ctx, orgB, hostB, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000733", assetType: inventory.AssetTypeSkill, product: "codex",
		scope: "user-settings", key: "skill", permission: "observed",
	})
	seedRollupFixture(t, store, ctx, orgB, hostB, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000732", assetType: inventory.AssetTypeSkill,
		product: "codex", scope: "user-settings", key: "skill-2", permission: "observed",
	})
	seedRollupFixture(t, store, ctx, orgB, hostB, rollupFixture{
		assetID: "00000000-0000-4000-8000-000000000735", assetType: inventory.AssetTypeAgent, product: "codex",
		scope: "installations", key: "install", permission: "observed",
	})

	productsA := assertEndpointProductsMatchOracle(t, store, ctx, orgA, hostA)
	if len(productsA) != 1 || productsA[0].AgentProduct != "claude-code" || productsA[0].AssetCount != 2 {
		t.Fatalf("orgA products = %+v", productsA)
	}
	productsB := assertEndpointProductsMatchOracle(t, store, ctx, orgB, hostB)
	if len(productsB) != 1 || productsB[0].AgentProduct != "codex" || productsB[0].AssetCount != 3 {
		t.Fatalf("orgB products = %+v", productsB)
	}

	statsA := assertOrgStatsMatchOracle(t, store, ctx, orgA)
	statsB := assertOrgStatsMatchOracle(t, store, ctx, orgB)
	if statsA.Components["skill"] != 1 || statsB.Components["skill"] != 2 {
		t.Fatalf("跨组织组件泄漏: orgA=%+v orgB=%+v", statsA.Components, statsB.Components)
	}
	if !reflect.DeepEqual(statsA.AgentProducts, []string{"claude-code"}) ||
		!reflect.DeepEqual(statsB.AgentProducts, []string{"codex"}) {
		t.Fatalf("跨组织产品泄漏: orgA=%v orgB=%v", statsA.AgentProducts, statsB.AgentProducts)
	}

	var rows int
	if err := store.pool.QueryRow(ctx, `SELECT COUNT(*) FROM endpoint_inventory_rollups`).Scan(&rows); err != nil {
		t.Fatalf("统计 rollup 行: %v", err)
	}
	if rows != 2 {
		t.Fatalf("rollup 行数 = %d，期望每组织各 1 行", rows)
	}
}

func TestInventoryRollupConcurrentWritesConverge(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	host := newAssetTestEndpoint(t, store, ctx, orgID, "rollup-concurrency-host")

	const workers = 8
	const perWorker = 4
	var wg sync.WaitGroup
	errs := make(chan error, workers*perWorker)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				assetID := fmt.Sprintf("00000000-0000-4000-8000-00000000%04d", 1000+w*perWorker+i)
				key := fmt.Sprintf("concurrent-%d-%d", w, i)
				permission := "observed"
				if i == perWorker-1 {
					permission = "not_found"
				}
				err := store.UpsertAssetObservation(ctx, orgID,
					inventory.Asset{ID: assetID, AssetType: inventory.AssetTypeSkill, Name: key, AgentProduct: "claude-code", Observed: true},
					inventory.AssetVersion{Version: "1.0", ContentHash: "hash-" + key, ContentState: "pending_upload"},
					inventory.EndpointAssetObservation{
						EndpointID: host, AgentProduct: "claude-code", SourceScope: "user-settings",
						SourceKey: key, PermissionState: permission,
					})
				if err != nil {
					errs <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发 UpsertAssetObservation: %v", err)
	}

	products := assertEndpointProductsMatchOracle(t, store, ctx, orgID, host)
	if len(products) != 1 {
		t.Fatalf("products = %+v", products)
	}
	if products[0].AssetCount != workers*(perWorker-1) || products[0].CoverageCount != workers {
		t.Fatalf("并发写入后 product = %+v，期望 asset_count=%d coverage_count=%d",
			products[0], workers*(perWorker-1), workers)
	}

	// 并发墓碑与补充写入交替后仍然收敛：最后一次重算一定看到全部已提交明细。
	var wg2 sync.WaitGroup
	errs2 := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg2.Add(1)
		go func(w int) {
			defer wg2.Done()
			if err := store.TombstoneAbsentObservations(ctx, orgID, host, "claude-code", "user-settings",
				[]string{fmt.Sprintf("concurrent-%d-0", w)}); err != nil {
				errs2 <- err
			}
		}(w)
	}
	wg2.Wait()
	close(errs2)
	for err := range errs2 {
		t.Fatalf("并发 TombstoneAbsentObservations: %v", err)
	}
	assertEndpointProductsMatchOracle(t, store, ctx, orgID, host)
	assertOrgStatsMatchOracle(t, store, ctx, orgID)
}

// TestInventoryRollupBackfillFromLegacyDetail 模拟迁移回填：明细已存在但没有
// 汇总行时，按桶执行与迁移相同的 sync 调用后，读侧结果与旧查询一致。
func TestInventoryRollupBackfillFromLegacyDetail(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	host := newAssetTestEndpoint(t, store, ctx, orgID, "rollup-backfill-host")

	insertLegacy := func(assetID, assetType, name, product, scope, key, permission, state string, metadata map[string]any) {
		if _, err := store.pool.Exec(ctx, `
INSERT INTO assets (id, organization_id, asset_type, name, agent_product)
VALUES ($1, $2, $3, $4, $5)`, assetID, orgID, assetType, name, product); err != nil {
			t.Fatalf("插入资产: %v", err)
		}
		raw, err := json.Marshal(metadata)
		if err != nil {
			t.Fatalf("metadata: %v", err)
		}
		if _, err := store.pool.Exec(ctx, `
INSERT INTO endpoint_asset_observations
  (organization_id, endpoint_id, agent_product, asset_id, source_scope, source_key, permission_state, state, metadata)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)`,
			orgID, host, product, assetID, scope, key, permission, state, raw); err != nil {
			t.Fatalf("插入观测: %v", err)
		}
	}
	insertLegacy("00000000-0000-4000-8000-000000000741", "skill", "skill-a", "claude-code", "user-settings", "skill-a", "observed", "observed", nil)
	insertLegacy("00000000-0000-4000-8000-000000000742", "skill", "skill-missing", "claude-code", "user-settings", "skill-missing", "not_found", "observed", nil)
	insertLegacy("00000000-0000-4000-8000-000000000743", "agent", "Claude Code", "claude-code", "installations", "install", "observed", "observed",
		map[string]any{"product_version": "2.0.0", "adapter_version": "1.1.0"})
	insertLegacy("00000000-0000-4000-8000-000000000744", "skill", "skill-removed", "claude-code", "user-settings", "skill-removed", "observed", "removed", nil)
	insertLegacy("00000000-0000-4000-8000-000000000745", "skill", "legacy-skill", "", "legacy", "legacy-skill", "observed", "observed", nil)

	if _, err := store.pool.Exec(ctx, `DELETE FROM endpoint_inventory_rollups`); err != nil {
		t.Fatalf("清空 rollup: %v", err)
	}
	// 与迁移 00107 相同的回填语句。
	if _, err := store.pool.Exec(ctx, `
SELECT endpoint_inventory_rollup_sync(organization_id, endpoint_id, agent_product)
FROM (
    SELECT DISTINCT organization_id, endpoint_id, agent_product
    FROM endpoint_asset_observations
) buckets`); err != nil {
		t.Fatalf("回填 rollup: %v", err)
	}

	products := assertEndpointProductsMatchOracle(t, store, ctx, orgID, host)
	if len(products) != 1 {
		t.Fatalf("products = %+v", products)
	}
	want := inventory.EndpointProduct{
		AgentProduct: "claude-code", ProductVersion: "2.0.0", AdapterVersion: "1.1.0",
		AssetCount: 2, CoverageCount: 1,
	}
	if got := products[0]; got.AgentProduct != want.AgentProduct || got.ProductVersion != want.ProductVersion ||
		got.AdapterVersion != want.AdapterVersion || got.AssetCount != want.AssetCount ||
		got.CoverageCount != want.CoverageCount {
		t.Fatalf("product = %+v，期望 %+v", got, want)
	}
	stats := assertOrgStatsMatchOracle(t, store, ctx, orgID)
	if stats.Unattributed != 1 || stats.Components["skill"] != 2 {
		t.Fatalf("回填后组织统计 = components %+v, unattributed %d", stats.Components, stats.Unattributed)
	}
}
