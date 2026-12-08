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
// 写路径不做增量加减：每次观测或墓碑变更后，在同一个事务里重算被触达的桶。
// endpoint_inventory_rollup_sync 内部先用行锁串行化同一桶的并发写入，再从
// 明细重算并 upsert，因此并发或重复写入后汇总始终等于明细，不会像增量计数
// 那样漂移。
func syncInventoryRollup(ctx context.Context, tx pgx.Tx, orgID, endpointID, agentProduct string) error {
	_, err := tx.Exec(ctx,
		`SELECT endpoint_inventory_rollup_sync($1, $2, $3)`,
		orgID, endpointID, agentProduct)
	return err
}
