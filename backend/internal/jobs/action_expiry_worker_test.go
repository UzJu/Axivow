package jobs

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// fakeActionExpiryStore records every sweep and replays queued per-call errors.
type fakeActionExpiryStore struct {
	mu      sync.Mutex
	calls   int
	nows    []time.Time
	errs    []error
	expired int64
	called  chan time.Time
}

func newFakeActionExpiryStore() *fakeActionExpiryStore {
	return &fakeActionExpiryStore{called: make(chan time.Time, 64)}
}

func (f *fakeActionExpiryStore) ExpireDueActionsAll(_ context.Context, now time.Time) (int64, error) {
	f.mu.Lock()
	f.calls++
	f.nows = append(f.nows, now)
	n := f.expired
	var err error
	if len(f.errs) > 0 {
		err = f.errs[0]
		f.errs = f.errs[1:]
	}
	f.mu.Unlock()
	select {
	case f.called <- now:
	default:
	}
	return n, err
}

func (f *fakeActionExpiryStore) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeActionExpiryStore) nowAt(i int) time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nows[i]
}

func (f *fakeActionExpiryStore) queueErrors(errs ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs = append(f.errs, errs...)
}

func waitForSweeps(t *testing.T, store *fakeActionExpiryStore, want int) {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for store.callCount() < want {
		select {
		case <-store.called:
		case <-timeout:
			t.Fatalf("等待 %d 次扫描超时，实际 %d 次", want, store.callCount())
		}
	}
}

func TestActionExpiryWorkerUsesInjectedClock(t *testing.T) {
	fixed := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	store := newFakeActionExpiryStore()
	store.expired = 2
	worker := NewActionExpiryWorker(nil, store, time.Hour).WithClock(func() time.Time { return fixed })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	waitForSweeps(t, store, 1)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后 Worker 未退出")
	}
	if got := store.nowAt(0); !got.Equal(fixed) {
		t.Fatalf("扫描时钟 = %v，期望 %v", got, fixed)
	}
}

func TestActionExpiryWorkerContinuesAfterStoreError(t *testing.T) {
	store := newFakeActionExpiryStore()
	store.queueErrors(errors.New("db down"), errors.New("db down"))
	worker := NewActionExpiryWorker(nil, store, 5*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	// 前两次扫描失败后，Worker 必须继续扫描到第三次。
	waitForSweeps(t, store, 3)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后 Worker 未退出")
	}
}

func TestActionExpiryWorkerStopsOnCancelledContext(t *testing.T) {
	store := newFakeActionExpiryStore()
	worker := NewActionExpiryWorker(nil, store, time.Hour)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("已取消的 ctx 未使 Worker 退出")
	}
	if got := store.callCount(); got != 0 {
		t.Fatalf("ctx 已取消时不应发起扫描，实际 %d 次", got)
	}
}

func TestActionExpiryWorkerScansEveryInterval(t *testing.T) {
	store := newFakeActionExpiryStore()
	worker := NewActionExpiryWorker(nil, store, 10*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	waitForSweeps(t, store, 3)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后 Worker 未退出")
	}
}

func TestActionExpiryWorkerDefaultInterval(t *testing.T) {
	worker := NewActionExpiryWorker(nil, newFakeActionExpiryStore(), 0)
	if worker.interval != 30*time.Second {
		t.Fatalf("默认间隔 = %v，期望 30s", worker.interval)
	}
}
