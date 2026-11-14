package app

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestKeepaliveParamsGuardsBackendMinTime(t *testing.T) {
	got := keepaliveParams(30 * time.Second)
	if got.Time != 30*time.Second || got.Timeout != 10*time.Second || !got.PermitWithoutStream {
		t.Fatalf("keepalive 参数 = %+v", got)
	}
	if small := keepaliveParams(time.Second); small.Time < 10*time.Second {
		t.Fatalf("心跳小于 10s 时 keepalive.Time = %v，会被 Backend EnforcementPolicy 拒绝", small.Time)
	}
}

type scriptedOutcome struct {
	advance time.Duration
	err     error
}

type scriptedRunner struct {
	now      *time.Time
	outcomes []scriptedOutcome
	idx      int
}

func (r *scriptedRunner) Run(context.Context) error {
	if r.idx >= len(r.outcomes) {
		return nil
	}
	o := r.outcomes[r.idx]
	r.idx++
	*r.now = r.now.Add(o.advance)
	return o.err
}

func TestBackoffResetsAfterStableStream(t *testing.T) {
	now := time.Unix(0, 0)
	var slept []time.Duration
	runner := &scriptedRunner{now: &now, outcomes: []scriptedOutcome{
		{advance: time.Second, err: status.Error(codes.Unavailable, "down-1")},
		{advance: 61 * time.Second, err: status.Error(codes.Unavailable, "down-2")}, // 稳定 > 60s
		{advance: time.Second, err: status.Error(codes.Unavailable, "down-3")},
	}}
	backoff := newReconnectBackoff()
	backoff.rand = func() float64 { return 0.5 }
	s := &reconnectSupervisor{
		Client:    runner,
		Backoff:   backoff,
		Now:       func() time.Time { return now },
		SetStatus: func(string) {},
		Sleep: func(_ context.Context, d time.Duration) bool {
			slept = append(slept, d)
			now = now.Add(d)
			return len(slept) < 3
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_ = s.Loop(ctx)

	if len(slept) != 3 {
		t.Fatalf("记录到 %d 次等待: %v", len(slept), slept)
	}
	// 第 1 次失败：base=1s，full jitter=0.75s。
	if slept[0] != 750*time.Millisecond {
		t.Fatalf("第 1 次等待 = %v，期望 750ms", slept[0])
	}
	// 稳定流（61s）后退避复位：紧接着的失败重新从 base 抖动开始（750ms），
	// 而不是继续翻倍成 1.5s。
	if slept[1] != 750*time.Millisecond {
		t.Fatalf("稳定流后等待 = %v，退避未复位（期望 750ms）", slept[1])
	}
	// 复位后再次翻倍：cur=2s，full jitter=1.5s。
	if slept[2] != 1500*time.Millisecond {
		t.Fatalf("第 3 次等待 = %v，期望 1500ms（复位后重新翻倍）", slept[2])
	}
}

func TestBackoffCapsAtMax(t *testing.T) {
	b := newReconnectBackoff()
	b.rand = func() float64 { return 0 }
	for i := 0; i < 20; i++ {
		b.Next()
	}
	if b.cur != reconnectMaxDelay {
		t.Fatalf("cur = %v，期望上限 %v", b.cur, reconnectMaxDelay)
	}
	b.Reset()
	if got := b.Next(); got < reconnectBaseDelay/2 || got >= reconnectBaseDelay {
		t.Fatalf("Reset 后首个等待 = %v，期望 [500ms,1s)", got)
	}
}

type runnerFunc func(context.Context) error

func (f runnerFunc) Run(ctx context.Context) error { return f(ctx) }

func TestSupervisorReturnsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &reconnectSupervisor{
		Client: runnerFunc(func(ctx context.Context) error { return ctx.Err() }),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if err := s.Loop(ctx); err != nil {
		t.Fatalf("Loop = %v，期望 nil", err)
	}
}
