package app

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeRollupProjector 按预设序列返回投影数，并记录调用次数。
type fakeRollupProjector struct {
	results []int
	calls   int
}

func (f *fakeRollupProjector) ProjectInventoryRollups(_ context.Context, _ int) (int, error) {
	f.calls++
	if f.calls <= len(f.results) {
		return f.results[f.calls-1], nil
	}
	return 0, nil
}

func discardRollupLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// TestDrainInventoryRollupsContinuesWhileBatchIsFull 锁定"一批满则立即继续"的
// 语义：返回满批后必须在同一次排空里再领取一轮，而不是留到下一个 tick。
func TestDrainInventoryRollupsContinuesWhileBatchIsFull(t *testing.T) {
	f := &fakeRollupProjector{results: []int{inventoryRollupProjectBatch, 0}}
	drainInventoryRollups(context.Background(), discardRollupLogger(), f)
	if f.calls != 2 {
		t.Fatalf("投影调用次数 = %d，期望 2（满批后继续排空一次）", f.calls)
	}
	var _ inventory.InventoryRollupProjector = f
}

// TestDrainInventoryRollupsStopsOnPartialBatch 锁定"不足一批即停止"的语义：
// 第一轮未满批时不得继续领取。
func TestDrainInventoryRollupsStopsOnPartialBatch(t *testing.T) {
	f := &fakeRollupProjector{results: []int{inventoryRollupProjectBatch - 1}}
	drainInventoryRollups(context.Background(), discardRollupLogger(), f)
	if f.calls != 1 {
		t.Fatalf("投影调用次数 = %d，期望 1（未满批即停止）", f.calls)
	}
}
