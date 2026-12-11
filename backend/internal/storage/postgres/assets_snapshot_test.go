package postgres

import (
	"context"
	"testing"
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
