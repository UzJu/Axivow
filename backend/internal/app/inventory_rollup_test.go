package app

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type fakeRollupProjector struct {
	calls atomic.Int32
}

func (f *fakeRollupProjector) ProjectInventoryRollups(_ context.Context, limit int) (int, error) {
	if f.calls.Add(1) == 1 {
		return limit, nil // 第一轮满批，触发继续排空
	}
	return 0, nil
}

// TestInventoryRollupProjectorDrainsUntilEmpty 锁定"一批满则立即继续"的语义：
// 第一轮返回满批后，循环必须在同一轮里再调用一次投影。
func TestInventoryRollupProjectorDrainsUntilEmpty(t *testing.T) {
	f := &fakeRollupProjector{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runInventoryRollupProjector(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), f)
	deadline := time.After(3 * time.Second)
	for f.calls.Load() < 2 {
		select {
		case <-deadline:
			t.Fatalf("投影循环只调用了 %d 次", f.calls.Load())
		case <-time.After(20 * time.Millisecond):
		}
	}
	var _ inventory.InventoryRollupProjector = f
}
