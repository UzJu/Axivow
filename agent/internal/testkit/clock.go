package testkit

import (
	"sync"
	"time"
)

// Timer 是 time.Timer 的最小子集。
type Timer interface {
	C() <-chan time.Time
	Stop() bool
	Reset(d time.Duration) bool
}

// Ticker 是 time.Ticker 的最小子集。
type Ticker interface {
	C() <-chan time.Time
	Stop()
	Reset(d time.Duration)
}

// Clock 只暴露 Agent 需要的四个操作；生产实现直接委托 time 包。
type Clock interface {
	Now() time.Time
	Since(t time.Time) time.Duration
	NewTimer(d time.Duration) Timer
	NewTicker(d time.Duration) Ticker
}

// SystemClock 是生产实现。
type SystemClock struct{}

// Now 返回当前时间。
func (SystemClock) Now() time.Time { return time.Now() }

// Since 返回 t 到现在的时间差。
func (SystemClock) Since(t time.Time) time.Duration { return time.Since(t) }

// NewTimer 创建真实 timer。
func (SystemClock) NewTimer(d time.Duration) Timer { return &systemTimer{t: time.NewTimer(d)} }

// NewTicker 创建真实 ticker。
func (SystemClock) NewTicker(d time.Duration) Ticker { return &systemTicker{t: time.NewTicker(d)} }

type systemTimer struct{ t *time.Timer }

func (t *systemTimer) C() <-chan time.Time { return t.t.C }
func (t *systemTimer) Stop() bool          { return t.t.Stop() }
func (t *systemTimer) Reset(d time.Duration) bool {
	return t.t.Reset(d)
}

type systemTicker struct{ t *time.Ticker }

func (t *systemTicker) C() <-chan time.Time { return t.t.C }
func (t *systemTicker) Stop()               { t.t.Stop() }
func (t *systemTicker) Reset(d time.Duration) {
	t.t.Reset(d)
}

// FakeClock 是手动推进的逻辑时钟。
type FakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

// NewFakeClock 以 start 为起点创建逻辑时钟。
func NewFakeClock(start time.Time) *FakeClock {
	return &FakeClock{now: start}
}

// Now 返回当前逻辑时间。
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Since 返回 t 到当前逻辑时间的差值。
func (c *FakeClock) Since(t time.Time) time.Duration { return c.Now().Sub(t) }

// NewTimer 创建逻辑 timer；d<=0 时在下一次 Advance（含 0）触发。
func (c *FakeClock) NewTimer(d time.Duration) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	ft := &fakeTimer{
		clock:    c,
		ch:       make(chan time.Time, 1),
		deadline: c.now.Add(d),
		active:   true,
	}
	c.timers = append(c.timers, ft)
	return ft
}

// NewTicker 创建逻辑 ticker；d<=0 与 time.NewTicker 一样 panic。
func (c *FakeClock) NewTicker(d time.Duration) Ticker {
	if d <= 0 {
		panic("testkit: non-positive interval for FakeClock.NewTicker")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ft := &fakeTimer{
		clock:    c,
		ch:       make(chan time.Time, 1),
		deadline: c.now.Add(d),
		ticker:   d,
		active:   true,
	}
	c.timers = append(c.timers, ft)
	return &fakeTicker{fakeTimer: ft}
}

// Advance 推进逻辑时间并触发所有到期 timer/ticker。ticker 在一次 Advance 中
// 最多投递一个 tick（与带缓冲的真实 ticker 一致的合并语义）。
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	now := c.now
	var fire []*fakeTimer
	for _, t := range c.timers {
		if !t.active {
			continue
		}
		if !t.deadline.After(now) {
			fire = append(fire, t)
			if t.ticker > 0 {
				for !t.deadline.After(now) {
					t.deadline = t.deadline.Add(t.ticker)
				}
			} else {
				t.active = false
			}
		}
	}
	c.mu.Unlock()
	for _, t := range fire {
		select {
		case t.ch <- now:
		default:
		}
	}
}

type fakeTimer struct {
	clock    *FakeClock
	ch       chan time.Time
	deadline time.Time
	ticker   time.Duration
	active   bool
}

func (t *fakeTimer) C() <-chan time.Time { return t.ch }

func (t *fakeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := t.active
	t.active = false
	if t.ticker == 0 {
		select {
		case <-t.ch:
		default:
		}
	}
	return was
}

func (t *fakeTimer) Reset(d time.Duration) bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := t.active
	t.deadline = t.clock.now.Add(d)
	t.active = true
	return was
}

type fakeTicker struct {
	fakeTimer *fakeTimer
}

func (t *fakeTicker) C() <-chan time.Time { return t.fakeTimer.C() }

func (t *fakeTicker) Stop() { t.fakeTimer.Stop() }

func (t *fakeTicker) Reset(d time.Duration) {
	if d <= 0 {
		panic("testkit: non-positive interval for FakeClock ticker Reset")
	}
	t.fakeTimer.clock.mu.Lock()
	defer t.fakeTimer.clock.mu.Unlock()
	t.fakeTimer.ticker = d
	t.fakeTimer.deadline = t.fakeTimer.clock.now.Add(d)
	t.fakeTimer.active = true
}

// 编译期断言。
var (
	_ Clock = SystemClock{}
	_ Clock = (*FakeClock)(nil)
)
