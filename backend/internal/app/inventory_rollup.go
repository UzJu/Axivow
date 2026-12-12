package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const (
	// inventoryRollupProjectInterval 是脏桶投影的扫描间隔。汇总是读模型，
	// 秒级延迟可接受；与 slowPathJobTimeout 一样是代码常量，不做部署配置。
	inventoryRollupProjectInterval = time.Second
	// inventoryRollupProjectBatch 是单次领取上限，控制单事务时长。
	inventoryRollupProjectBatch = 50
)

// drainInventoryRollups 把脏桶排空：一批满则立即继续领取，直到不足一批或出错。
func drainInventoryRollups(ctx context.Context, logger *slog.Logger, store inventory.InventoryRollupProjector) {
	for {
		n, err := store.ProjectInventoryRollups(ctx, inventoryRollupProjectBatch)
		if err != nil {
			if ctx.Err() == nil {
				logger.Warn("资产汇总投影失败", "error", err)
			}
			return
		}
		if n < inventoryRollupProjectBatch {
			return
		}
	}
}

// runInventoryRollupProjector 在 Worker 中异步重算端点资产汇总。
// 每轮把脏桶排空（一批满即继续），ctx 取消时退出。
func runInventoryRollupProjector(ctx context.Context, logger *slog.Logger, store inventory.InventoryRollupProjector) {
	if logger == nil {
		logger = slog.Default()
	}
	ticker := time.NewTicker(inventoryRollupProjectInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			drainInventoryRollups(ctx, logger, store)
		}
	}
}
