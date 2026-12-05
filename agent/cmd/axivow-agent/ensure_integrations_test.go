package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/integration"
)

func TestEnsureBackoffAfter(t *testing.T) {
	base := time.Minute
	backoff := ensureBackoff{base: base, max: 10 * time.Minute}
	for i, want := range []time.Duration{base, 2 * base, 4 * base, 8 * base, 10 * time.Minute, 10 * time.Minute} {
		delay, next := backoff.after(true)
		if delay != want {
			t.Fatalf("第 %d 次失败等待 = %v，期望 %v", i+1, delay, want)
		}
		backoff = next
	}
	delay, next := backoff.after(false)
	if delay != base {
		t.Fatalf("成功后的等待 = %v，期望基础间隔 %v", delay, base)
	}
	if next.current != 0 {
		t.Fatalf("成功后退避未清空: %v", next.current)
	}
	if delay, _ := next.after(true); delay != base {
		t.Fatalf("恢复后的首次失败等待 = %v，期望 %v", delay, base)
	}
}

func TestEnsureBackoffNeverBelowBaseInterval(t *testing.T) {
	// 配置的周期长于退避上限时，退避不能把周期缩短到上限。
	backoff := ensureBackoff{base: 30 * time.Minute, max: 10 * time.Minute}
	delay, next := backoff.after(true)
	if delay != 30*time.Minute {
		t.Fatalf("首次失败等待 = %v，期望基础间隔", delay)
	}
	delay, _ = next.after(true)
	if delay != 30*time.Minute {
		t.Fatalf("连续失败等待 = %v，期望不低于基础间隔", delay)
	}
}

func TestNextWake(t *testing.T) {
	now := time.Unix(1000, 0)
	due := []time.Time{now.Add(2 * time.Second), now.Add(time.Second), now.Add(3 * time.Second)}
	if got := nextWake(now, due); got != time.Second {
		t.Fatalf("nextWake = %v，期望 1s", got)
	}
	if got := nextWake(now.Add(5*time.Second), due); got != 0 {
		t.Fatalf("全部过期时 nextWake = %v，期望 0", got)
	}
	if got := nextWake(now, nil); got != 0 {
		t.Fatalf("空列表 nextWake = %v，期望 0", got)
	}
}

func TestEnsureLogStateThrottlesRepeatedErrors(t *testing.T) {
	var lines []string
	logf := func(format string, args ...any) {
		lines = append(lines, fmt.Sprintf(format, args...))
	}
	throttle := 10 * time.Minute
	now := time.Unix(1000, 0)
	errA := errors.New("boom")
	errB := errors.New("other")
	var state ensureLogState

	state.record("codex", errA, now, throttle, logf)                     // 记录
	state.record("codex", errA, now.Add(time.Minute), throttle, logf)    // 节流
	state.record("codex", errB, now.Add(2*time.Minute), throttle, logf)  // 消息变化
	state.record("codex", errA, now.Add(3*time.Minute), throttle, logf)  // 消息变化
	state.record("codex", errA, now.Add(20*time.Minute), throttle, logf) // 超过节流窗口
	state.record("codex", nil, now.Add(21*time.Minute), throttle, logf)  // 恢复
	state.record("codex", nil, now.Add(22*time.Minute), throttle, logf)  // 不重复报告

	if len(lines) != 5 {
		t.Fatalf("日志行数 = %d，期望 5: %q", len(lines), lines)
	}
	if !strings.Contains(lines[4], "已恢复") {
		t.Fatalf("最后一行应报告恢复: %q", lines[4])
	}
}

func TestEnsureLoopRunsImmediatelyAndPeriodically(t *testing.T) {
	a := integration.NewCodex()
	calls := make(chan struct{}, 16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runEnsureLoop(ctx, 5*time.Millisecond, []integration.Adapter{a}, func(integration.Adapter) error {
			calls <- struct{}{}
			return nil
		}, func(string, ...any) {})
	}()
	for i := 0; i < 3; i++ {
		select {
		case <-calls:
		case <-time.After(2 * time.Second):
			t.Fatal("周期安装未按期执行")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("取消 ctx 后循环未退出")
	}
}

func TestEnsureLoopAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	runEnsureLoop(ctx, time.Minute, []integration.Adapter{integration.NewCodex()}, func(integration.Adapter) error {
		called = true
		return nil
	}, func(string, ...any) {})
	if called {
		t.Fatal("ctx 已取消时不应执行安装")
	}
	runEnsureLoop(context.Background(), time.Minute, nil, func(integration.Adapter) error {
		called = true
		return nil
	}, func(string, ...any) {})
	if called {
		t.Fatal("空 adapter 列表不应执行安装")
	}
}
