package app

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// fakeSweeper 记录离线巡检调用参数，用于验证阈值单位与组织作用域。
type fakeSweeper struct {
	mu        sync.Mutex
	org       identity.Organization
	calls     []sweepCall
	ch        chan struct{}
	markCount int64
}

type sweepCall struct {
	orgID     string
	threshold time.Duration
}

func (f *fakeSweeper) GetOrganization(_ context.Context) (identity.Organization, error) {
	return f.org, nil
}

func (f *fakeSweeper) MarkStaleEndpointsOffline(_ context.Context, orgID string, threshold time.Duration) (int64, error) {
	f.mu.Lock()
	f.calls = append(f.calls, sweepCall{orgID: orgID, threshold: threshold})
	count := f.markCount
	f.mu.Unlock()
	select {
	case f.ch <- struct{}{}:
	default:
	}
	return count, nil
}

func (f *fakeSweeper) recorded() []sweepCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sweepCall(nil), f.calls...)
}

func TestRunOfflineSweeperUsesConfiguredThresholdAndOrg(t *testing.T) {
	sweeper := &fakeSweeper{
		org: identity.Organization{ID: "org-1"},
		ch:  make(chan struct{}, 8),
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runOfflineSweeper(ctx, logger, sweeper, 90*time.Second, 10*time.Millisecond)
		close(done)
	}()

	// 启动即巡检一次，随后按 interval 重复；等待至少两次调用。
	for i := 0; i < 2; i++ {
		select {
		case <-sweeper.ch:
		case <-time.After(2 * time.Second):
			t.Fatal("离线巡检未按周期执行")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后离线巡检未退出")
	}

	calls := sweeper.recorded()
	if len(calls) < 2 {
		t.Fatalf("calls = %d, want >= 2", len(calls))
	}
	for _, c := range calls {
		if c.orgID != "org-1" {
			t.Fatalf("巡检组织 = %q, want org-1", c.orgID)
		}
		if c.threshold != 90*time.Second {
			t.Fatalf("阈值 = %s, want 90s", c.threshold)
		}
	}
}
