package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// syncInventoryRollup recomputes the (org, endpoint, product) rollup row from
// observation detail inside the caller's transaction.
//
// endpoint_inventory_rollups 是端点资产页和抽屉的汇总读模型，按
// (organization_id, endpoint_id, agent_product) 保存成功识别数、覆盖缺口数、
// 产品/adapter 版本和按类型的资产 ID 投影。assets_by_type 形如
// {"positive": {"<asset_type>": ["<asset_id>", ...]},
//
//	"coverage": {"<asset_type>": ["<asset_id>", ...]}}，组织级统计据此做跨桶
//
// 去重，而不是把各桶计数相加（同一资产可能出现在多个端点/产品桶）。
//
// 写路径只标记 inventory_rollup_dirty；本函数由投影器在自身事务内调用，按桶
// 全量重算。endpoint_inventory_rollup_sync 内部先用行锁串行化同一桶的并发写入，
// 再从明细重算并 upsert，因此并发或重复投影后汇总始终等于明细，不会像增量
// 计数那样漂移。
func syncInventoryRollup(ctx context.Context, tx pgx.Tx, orgID, endpointID, agentProduct string) error {
	_, err := tx.Exec(ctx,
		`SELECT endpoint_inventory_rollup_sync($1, $2, $3)`,
		orgID, endpointID, agentProduct)
	return err
}

// ProjectInventoryRollups 领取至多 limit 个脏桶并重算汇总，返回投影数。
// 领用使用 FOR UPDATE SKIP LOCKED 支持多 Worker；删除带版本号栅栏：
// 投影期间被再次标记（version 递增）的行保留给下一轮。
func (s *Store) ProjectInventoryRollups(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
SELECT organization_id, endpoint_id, agent_product, version
FROM inventory_rollup_dirty
ORDER BY updated_at, endpoint_id, agent_product
LIMIT $1
FOR UPDATE SKIP LOCKED`, limit)
	if err != nil {
		return 0, err
	}
	type claim struct {
		orgID, endpointID, product string
		version                    int64
	}
	var claims []claim
	for rows.Next() {
		var c claim
		if err := rows.Scan(&c.orgID, &c.endpointID, &c.product, &c.version); err != nil {
			rows.Close()
			return 0, err
		}
		claims = append(claims, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, c := range claims {
		if err := syncInventoryRollup(ctx, tx, c.orgID, c.endpointID, c.product); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `
DELETE FROM inventory_rollup_dirty
WHERE organization_id = $1 AND endpoint_id = $2 AND agent_product = $3 AND version = $4`,
			c.orgID, c.endpointID, c.product, c.version); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(claims), nil
}
