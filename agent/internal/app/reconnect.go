package app

import (
	"context"
	"log/slog"
	"math/rand"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"
)

const (
	// reconnectBaseDelay / reconnectMaxDelay 是重连退避的下限与上限；等待值
	// 取 full jitter ∈ [cur/2, cur)。
	reconnectBaseDelay = time.Second
	reconnectMaxDelay  = 60 * time.Second
	// stableStreamAfter 定义“稳定连接”：存活达到该时长后退避复位。
	stableStreamAfter = 60 * time.Second
	// authRetryInterval 是 Unauthenticated/PermissionDenied 进入 degraded 后的
	// 固定重试周期（期间重读身份文件）。
	authRetryInterval = 30 * time.Second
	// authLogInterval 限流同一错误码的日志（状态迁移才立即记录）。
	authLogInterval = 10 * time.Minute
	// minKeepaliveTime 必须 ≥ Backend EnforcementPolicy.MinTime；否则 ping 会被
	// GOAWAY(ENHANCE_YOUR_CALM)。发布门禁见计划 Task 6。
	minKeepaliveTime = 10 * time.Second
	keepaliveTimeout = 10 * time.Second
)

// keepaliveParams derives gRPC client keepalive parameters from the heartbeat
// cadence. A dead peer is usually detected within Time+Timeout (~40s at the
// default 30s). PermitWithoutStream lets pings run while the control stream is
// briefly absent during reconnect.
func keepaliveParams(heartbeat time.Duration) keepalive.ClientParameters {
	t := heartbeat
	if t < minKeepaliveTime {
		t = minKeepaliveTime
	}
	return keepalive.ClientParameters{Time: t, Timeout: keepaliveTimeout, PermitWithoutStream: true}
}

// runner is the reconnectable control stream.
type runner interface {
	Run(context.Context) error
}

// reconnectBackoff implements full-jitter exponential backoff.
type reconnectBackoff struct {
	Base time.Duration
	Max  time.Duration
	rand func() float64
	cur  time.Duration
}

func newReconnectBackoff() *reconnectBackoff {
	return &reconnectBackoff{Base: reconnectBaseDelay, Max: reconnectMaxDelay, rand: rand.Float64}
}

func (b *reconnectBackoff) Reset() { b.cur = 0 }

func (b *reconnectBackoff) advance() {
	if b.Base <= 0 {
		b.Base = reconnectBaseDelay
	}
	if b.Max < b.Base {
		b.Max = reconnectMaxDelay
	}
	if b.cur == 0 {
		b.cur = b.Base
		return
	}
	b.cur *= 2
	if b.cur > b.Max {
		b.cur = b.Max
	}
}

// Peek returns the delay ceiling the next Next call will jitter within.
func (b *reconnectBackoff) Peek() time.Duration {
	b.advance()
	return b.cur
}

// Next advances the backoff and returns a full-jitter delay ∈ [cur/2, cur).
func (b *reconnectBackoff) Next() time.Duration {
	b.advance()
	if b.rand == nil {
		b.rand = rand.Float64
	}
	half := b.cur / 2
	return half + time.Duration(b.rand()*float64(half))
}

// reconnectSupervisor drives Client.Run until ctx is cancelled. It resets the
// backoff after a stable stream, enters an explicit degraded/auth state on
// Unauthenticated (re-reading the identity instead of retrying an old token),
// and rate-limits repeated logs.
type reconnectSupervisor struct {
	Client    runner
	Reload    func() (bool, error)
	SetStatus func(string)
	Backoff   *reconnectBackoff
	Sleep     func(context.Context, time.Duration) bool
	Now       func() time.Time
	Logger    *slog.Logger
	AuthRetry time.Duration

	lastCode  codes.Code
	lastLogAt time.Time
	logged    bool
}

func (s *reconnectSupervisor) applyDefaults() {
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.Sleep == nil {
		s.Sleep = sleepCtx
	}
	if s.Backoff == nil {
		s.Backoff = newReconnectBackoff()
	}
	if s.Logger == nil {
		s.Logger = slog.Default()
	}
	if s.SetStatus == nil {
		s.SetStatus = func(string) {}
	}
	if s.AuthRetry <= 0 {
		s.AuthRetry = authRetryInterval
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// shouldLog reports whether this code should be logged now: first occurrence
// or a state transition is logged immediately, repeats are limited to
// authLogInterval.
func (s *reconnectSupervisor) shouldLog(code codes.Code) bool {
	now := s.Now()
	if s.logged && s.lastCode == code && now.Sub(s.lastLogAt) < authLogInterval {
		return false
	}
	s.logged = true
	s.lastCode = code
	s.lastLogAt = now
	return true
}

func (s *reconnectSupervisor) Loop(ctx context.Context) error {
	s.applyDefaults()
	for {
		started := s.Now()
		err := s.Client.Run(ctx)
		if ctx.Err() != nil {
			return nil
		}
		// 稳定连接帮助退避复位：下一次失败从 [Base/2, Base) 重新开始。
		if s.Now().Sub(started) >= stableStreamAfter {
			s.Backoff.Reset()
		}
		code := status.Code(err)
		if code == codes.Unauthenticated || code == codes.PermissionDenied {
			s.SetStatus("degraded")
			var changed bool
			var reloadErr error
			if s.Reload != nil {
				changed, reloadErr = s.Reload()
			}
			if s.shouldLog(codes.Unauthenticated) {
				s.Logger.Error("Agent 令牌无效或已被撤销，进入 degraded；检测到重新 enroll 后自动恢复（无需重启）",
					"code", code.String(), "error", err, "identity_changed", changed, "reload_error", reloadErr)
			}
			if changed {
				// 新身份已生效：重置退避并立即重试，而不是继续用旧令牌等待。
				s.Backoff.Reset()
			}
			if !s.Sleep(ctx, s.AuthRetry) {
				return nil
			}
			continue
		}
		if err != nil {
			s.SetStatus("degraded")
			wait := s.Backoff.Next()
			if s.shouldLog(code) {
				s.Logger.Warn("控制流断开，准备重连", "code", code.String(), "error", err, "backoff", wait)
			}
			if !s.Sleep(ctx, wait) {
				return nil
			}
			continue
		}
		// Run 正常返回（例如对端关闭流被归一化为 nil）：不是稳定连接，按
		// 短暂失败退避，避免热循环。
		if !s.Sleep(ctx, s.Backoff.Next()) {
			return nil
		}
	}
}
