package testkit_test

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/testkit"
)

func TestFakeClockAdvanceFiresTimers(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := testkit.NewFakeClock(start)

	first := clock.NewTimer(10 * time.Second)
	second := clock.NewTimer(5 * time.Second)

	clock.Advance(6 * time.Second)
	if got := <-second.C(); !got.Equal(start.Add(6 * time.Second)) {
		t.Fatalf("second 触发时间 = %v", got)
	}
	select {
	case got := <-first.C():
		t.Fatalf("first 不应在 6s 时触发: %v", got)
	default:
	}

	clock.Advance(4 * time.Second)
	if got := <-first.C(); !got.Equal(start.Add(10 * time.Second)) {
		t.Fatalf("first 触发时间 = %v", got)
	}
	if got := clock.Now(); !got.Equal(start.Add(10 * time.Second)) {
		t.Fatalf("Now = %v", got)
	}
	if d := clock.Since(start); d != 10*time.Second {
		t.Fatalf("Since = %v", d)
	}
}

func TestFakeClockTickerStops(t *testing.T) {
	clock := testkit.NewFakeClock(time.Unix(0, 0))
	ticker := clock.NewTicker(time.Second)

	clock.Advance(time.Second)
	<-ticker.C()
	clock.Advance(3 * time.Second)
	<-ticker.C() // 合并为一次 tick

	ticker.Stop()
	clock.Advance(10 * time.Second)
	select {
	case <-ticker.C():
		t.Fatal("Stop 后 ticker 不应再触发")
	default:
	}
}

func TestFakeClockTimerStopAndReset(t *testing.T) {
	clock := testkit.NewFakeClock(time.Unix(0, 0))
	timer := clock.NewTimer(time.Second)
	if !timer.Stop() {
		t.Fatal("Stop 应返回 true")
	}
	clock.Advance(2 * time.Second)
	select {
	case <-timer.C():
		t.Fatal("Stop 后 timer 不应触发")
	default:
	}
	if timer.Reset(time.Second) {
		t.Fatal("已停止的 timer Reset 应返回 false")
	}
	clock.Advance(time.Second)
	select {
	case <-timer.C():
	default:
		t.Fatal("Reset 后 timer 应触发")
	}
}

func TestSystemClock(t *testing.T) {
	var c testkit.Clock = testkit.SystemClock{}
	now := c.Now()
	if now.IsZero() {
		t.Fatal("Now 为零值")
	}
	timer := c.NewTimer(10 * time.Millisecond)
	select {
	case <-timer.C():
	case <-time.After(time.Second):
		t.Fatal("SystemClock timer 未触发")
	}
	ticker := c.NewTicker(5 * time.Millisecond)
	select {
	case <-ticker.C():
	case <-time.After(time.Second):
		t.Fatal("SystemClock ticker 未触发")
	}
	ticker.Stop()
}
