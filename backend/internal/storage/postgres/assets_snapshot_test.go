package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// seedSnapshotOrg 建一个测试组织；资产与 rollup 用例共用。
func seedSnapshotOrg(t *testing.T, store *Store, ctx context.Context, name string) string {
	t.Helper()
	var orgID string
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO organizations (name) VALUES ($1) RETURNING id`, name).Scan(&orgID); err != nil {
		t.Fatalf("建组织: %v", err)
	}
	return orgID
}

func TestProjectInventoryRollupsUpdatesRollupAndClearsDirty(t *testing.T) {
	resetTestSchema(t)
	store := newTestStore(t)
	defer store.Close()
	ctx := context.Background()
	orgID := seedSnapshotOrg(t, store, ctx, "org-rollup-project")
	ep := seedAggregateEndpoint(t, store, ctx, orgID, "host-proj")

	// 直接种一条观测与一行脏标记，模拟写入方已提交但投影尚未运行。
	if _, err := store.pool.Exec(ctx, `
INSERT INTO assets (organization_id, asset_type, name, agent_product)
VALUES ($1, 'agent', 'Claude Code', 'claude-code')`, orgID); err != nil {
		t.Fatalf("插入资产: %v", err)
	}
	var assetID string
	if err := store.pool.QueryRow(ctx,
		`SELECT id FROM assets WHERE organization_id=$1 AND name='Claude Code'`, orgID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO endpoint_asset_observations
  (organization_id, endpoint_id, agent_product, asset_id, source_scope, source_key, permission_state, state, metadata)
VALUES ($1, $2, 'claude-code', $3, 'user', 'install:claude-code', 'observed', 'observed', '{}'::jsonb)`,
		orgID, ep.ID, assetID); err != nil {
		t.Fatalf("插入观测: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO inventory_rollup_dirty (organization_id, endpoint_id, agent_product)
VALUES ($1, $2, 'claude-code')`, orgID, ep.ID); err != nil {
		t.Fatalf("插入脏标记: %v", err)
	}

	n, err := store.ProjectInventoryRollups(ctx, 10)
	if err != nil {
		t.Fatalf("投影失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("投影数 = %d，期望 1", n)
	}
	var assetCount int
	if err := store.pool.QueryRow(ctx,
		`SELECT asset_count FROM endpoint_inventory_rollups WHERE endpoint_id=$1 AND agent_product='claude-code'`,
		ep.ID).Scan(&assetCount); err != nil {
		t.Fatalf("读取 rollup: %v", err)
	}
	if assetCount != 1 {
		t.Fatalf("rollup asset_count = %d，期望 1", assetCount)
	}
	var dirty int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM inventory_rollup_dirty WHERE endpoint_id=$1`, ep.ID).Scan(&dirty); err != nil {
		t.Fatal(err)
	}
	if dirty != 0 {
		t.Fatalf("投影后脏桶应为空，得到 %d", dirty)
	}
}

func TestApplyAssetSnapshotMarksDirtyWithoutRollup(t *testing.T) {
	resetTestSchema(t)
	store := newTestStore(t)
	defer store.Close()
	ctx := context.Background()
	orgID := seedSnapshotOrg(t, store, ctx, "org-snapshot-batch")
	ep := seedAggregateEndpoint(t, store, ctx, orgID, "host-snap")

	in := inventory.AssetSnapshotWrite{
		Observations: []inventory.AssetSnapshotObservation{{
			Asset:   inventory.Asset{AssetType: inventory.AssetTypeAgent, Name: "Claude Code", AgentProduct: "claude-code"},
			Version: inventory.AssetVersion{Version: "1.2.3"},
			Observation: inventory.EndpointAssetObservation{
				EndpointID: ep.ID, AgentProduct: "claude-code",
				SourceScope: "user", SourceKey: "install:claude-code",
			},
		}},
		Products: []string{"claude-code"},
	}
	if err := store.ApplyAssetSnapshot(ctx, orgID, ep.ID, in); err != nil {
		t.Fatalf("ApplyAssetSnapshot: %v", err)
	}
	var obs int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM endpoint_asset_observations WHERE endpoint_id=$1`, ep.ID).Scan(&obs); err != nil {
		t.Fatal(err)
	}
	if obs != 1 {
		t.Fatalf("观测数 = %d，期望 1", obs)
	}
	// 写入路径不得同步 rollup
	var rollup int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM endpoint_inventory_rollups WHERE endpoint_id=$1`, ep.ID).Scan(&rollup); err != nil {
		t.Fatal(err)
	}
	if rollup != 0 {
		t.Fatalf("写入路径不得同步 rollup，得到 %d 行", rollup)
	}
	// 脏桶恰好一行，投影后 rollup 生效
	var dirty int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM inventory_rollup_dirty WHERE endpoint_id=$1`, ep.ID).Scan(&dirty); err != nil {
		t.Fatal(err)
	}
	if dirty != 1 {
		t.Fatalf("脏桶数 = %d，期望 1", dirty)
	}
	if n, err := store.ProjectInventoryRollups(ctx, 10); err != nil || n != 1 {
		t.Fatalf("投影 = (%d, %v)，期望 (1, nil)", n, err)
	}
}

// TestApplyAssetSnapshotBumpsDirtyVersionOnRemark 证明重复快照只递增脏桶版本号：
// 投影器的版本栅栏据此识别"投影期间被再次标记"的行，避免丢掉最后一次更新。
func TestApplyAssetSnapshotBumpsDirtyVersionOnRemark(t *testing.T) {
	resetTestSchema(t)
	store := newTestStore(t)
	defer store.Close()
	ctx := context.Background()
	orgID := seedSnapshotOrg(t, store, ctx, "org-snapshot-remark")
	ep := seedAggregateEndpoint(t, store, ctx, orgID, "host-remark")

	in := inventory.AssetSnapshotWrite{Products: []string{"claude-code"}}
	if err := store.ApplyAssetSnapshot(ctx, orgID, ep.ID, in); err != nil {
		t.Fatalf("首次 ApplyAssetSnapshot: %v", err)
	}
	if err := store.ApplyAssetSnapshot(ctx, orgID, ep.ID, in); err != nil {
		t.Fatalf("再次 ApplyAssetSnapshot: %v", err)
	}
	var version int64
	if err := store.pool.QueryRow(ctx,
		`SELECT version FROM inventory_rollup_dirty WHERE endpoint_id=$1`, ep.ID).Scan(&version); err != nil {
		t.Fatalf("读取脏桶版本: %v", err)
	}
	if version != 2 {
		t.Fatalf("脏桶版本 = %d，期望 2", version)
	}
}

func TestInventoryRollupDirtyTableMigrates(t *testing.T) {
	resetTestSchema(t)
	store := newTestStore(t)
	defer store.Close()
	ctx := context.Background()
	var n int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM inventory_rollup_dirty`).Scan(&n); err != nil {
		t.Fatalf("查询脏队列表失败: %v", err)
	}
	if n != 0 {
		t.Fatalf("新库脏队列应为空，得到 %d", n)
	}
}
