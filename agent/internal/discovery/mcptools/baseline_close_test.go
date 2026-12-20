package mcptools

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestBaselineClosedRejectsObserveAndFlushWithoutTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		b := &MCPToolBaseline{dir: dir}
		writes := 0
		b.writeFile = func(data []byte) error {
			writes++
			return writeBaselineFile(dir, data)
		}
		key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}
		t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
		if _, err := b.Observe(key, "hash-a", false, 10, boolValue(false), t0); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Observe(key, "hash-a", false, 10, boolValue(false), t0.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
		if writes != 2 {
			t.Fatalf("Close 应刷写 pending 观测，写入次数 = %d，期望 2", writes)
		}
		obs, err := b.Observe(key, "hash-b", false, 10, boolValue(false), t0.Add(2*time.Second))
		if !errors.Is(err, ErrBaselineClosed) {
			t.Fatalf("Close 后 Observe 错误 = %v，期望 ErrBaselineClosed", err)
		}
		if obs.Change != MCPToolChangeNotObserved {
			t.Fatalf("Close 后 Observe change = %q", obs.Change)
		}
		if err := b.Flush(); !errors.Is(err, ErrBaselineClosed) {
			t.Fatalf("Close 后 Flush 错误 = %v，期望 ErrBaselineClosed", err)
		}
		time.Sleep(3 * baselineObservationFlushInterval)
		synctest.Wait()
		if writes != 2 {
			t.Fatalf("Close 后不应再写入或创建定时器，写入次数 = %d", writes)
		}
		b.mu.Lock()
		timer := b.flushTimer
		b.mu.Unlock()
		if timer != nil {
			t.Fatal("Close 后不应保留定时器")
		}
		if err := b.Close(); err != nil {
			t.Fatalf("重复 Close 应幂等: %v", err)
		}
	})
}

func TestBaselineCloseSaveFailureStaysClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		b := &MCPToolBaseline{dir: dir}
		calls := 0
		b.writeFile = func([]byte) error {
			calls++
			return errors.New("disk unavailable")
		}
		key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}
		t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
		if _, err := b.Observe(key, "hash-a", false, 10, boolValue(false), t0); err == nil {
			t.Fatal("首次保存失败应返回错误")
		}
		if err := b.Close(); err == nil {
			t.Fatal("Close 保存失败应返回错误")
		}
		afterClose := calls
		if _, err := b.Observe(key, "hash-a", false, 10, boolValue(false), t0.Add(time.Second)); !errors.Is(err, ErrBaselineClosed) {
			t.Fatalf("Close 失败后仍应保持关闭，Observe 错误 = %v", err)
		}
		if err := b.Flush(); !errors.Is(err, ErrBaselineClosed) {
			t.Fatalf("Close 失败后 Flush 错误 = %v", err)
		}
		time.Sleep(3 * baselineObservationFlushInterval)
		synctest.Wait()
		if calls != afterClose {
			t.Fatalf("关闭后不应安排后台重试，写入调用 = %d，期望 %d", calls, afterClose)
		}
		b.mu.Lock()
		timer := b.flushTimer
		b.mu.Unlock()
		if timer != nil {
			t.Fatal("Close 失败后不应重新创建定时器")
		}
	})
}

func TestBaselineConcurrentCloseAndObserve(t *testing.T) {
	dir := t.TempDir()
	b := &MCPToolBaseline{dir: dir}
	key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}
	if _, err := b.Observe(key, "hash-a", false, 10, boolValue(false), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_, err := b.Observe(key, "hash-a", false, 10, boolValue(false), time.Now().UTC())
				if err != nil && !errors.Is(err, ErrBaselineClosed) {
					errCh <- err
					return
				}
			}
		}()
	}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := b.Close(); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发 Close/Observe 返回意外错误: %v", err)
	}
	if _, err := b.Observe(key, "hash-a", false, 10, boolValue(false), time.Now().UTC()); !errors.Is(err, ErrBaselineClosed) {
		t.Fatalf("最终 Observe 错误 = %v，期望 ErrBaselineClosed", err)
	}
	if err := b.Flush(); !errors.Is(err, ErrBaselineClosed) {
		t.Fatalf("最终 Flush 错误 = %v，期望 ErrBaselineClosed", err)
	}
}

func TestBaselineRegistrySerializesCloseAndNew(t *testing.T) {
	dir := t.TempDir()
	first := NewMCPToolBaseline(dir)
	t.Cleanup(func() { _ = CloseMCPToolBaseline(dir) })
	key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}
	t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	if _, err := first.Observe(key, "hash-a", false, 10, boolValue(false), t0); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Observe(key, "hash-a", false, 10, boolValue(false), t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	orig := baselineWriteFile
	t.Cleanup(func() { baselineWriteFile = orig })
	var active, maxActive int32
	closedSaveStarted := make(chan struct{}, 1)
	baselineWriteFile = func(targetDir string, data []byte) error {
		cur := atomic.AddInt32(&active, 1)
		for {
			prev := atomic.LoadInt32(&maxActive)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxActive, prev, cur) {
				break
			}
		}
		select {
		case closedSaveStarted <- struct{}{}:
		default:
		}
		time.Sleep(50 * time.Millisecond)
		err := orig(targetDir, data)
		atomic.AddInt32(&active, -1)
		return err
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- CloseMCPToolBaseline(dir) }()
	<-closedSaveStarted
	second := NewMCPToolBaseline(dir)
	if second == first {
		t.Fatal("关闭后应创建新实例")
	}
	if _, err := second.Observe(MCPToolKey{Server: "github", Tool: "other", Scope: "model_visible"}, "hash-b", false, 10, boolValue(false), t0); err != nil {
		t.Fatal(err)
	}
	if err := <-closeDone; err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&maxActive); got != 1 {
		t.Fatalf("同一目录基线写入并发峰值 = %d，期望串行化写入", got)
	}
	if err := CloseMCPToolBaseline(dir); err != nil {
		t.Fatal(err)
	}
}
