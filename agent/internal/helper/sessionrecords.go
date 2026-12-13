package helper

// 每用户会话记录清理。
//
// Linux 主服务以 systemd ProtectHome=read-only 运行，删除用户
// ~/.axivow/sessions 下过期会话记录会得到 EROFS，只能持续上报清理失败。
// 用户目录的清理因此由以用户身份运行的 per-user helper 接管；主服务侧只需
// 处理守护进程自己的 spool 目录。helper 沿用与主服务相同的保留参数
// （state.session_record_ttl_hours / state.session_record_max_per_user），
// 失败只写 WARN 日志，与用户 spool 回收先例一致，不在 helper 侧上报
// 覆盖缺口事件。

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	// DefaultSessionRecordTTL 在配置未给出 TTL 时使用，与主服务维护清理一致。
	DefaultSessionRecordTTL = 24 * time.Hour
	// DefaultSessionRecordMaxPerUser 在配置未给出每用户上限时使用。
	DefaultSessionRecordMaxPerUser = 1024
	// DefaultSessionRecordsCleanupInterval 在未配置维护周期时使用。
	DefaultSessionRecordsCleanupInterval = 10 * time.Minute
)

// SessionRecordsCleanupOptions 描述一次用户目录会话记录清理循环。
type SessionRecordsCleanupOptions struct {
	// BaseDir 是用户级基础目录，清理目标是 <BaseDir>/sessions。
	BaseDir string
	// Interval 是两次清理之间的间隔；<= 0 时使用默认值。
	Interval time.Duration
	// TTL 是会话记录的最长保留时间；<= 0 时使用默认值。
	TTL time.Duration
	// MaxPerUser 是保留的会话记录上限；<= 0 时使用默认值。
	MaxPerUser int
	// Logf 记录清理失败；为空时丢弃日志。
	Logf func(format string, args ...any)
}

// normalized 补齐未配置的周期、TTL、上限与日志函数。config.Load 通常已写入
// 默认值，这里仍保留兜底，使 helper 在裸配置或测试配置下也能安全运行。
func (o SessionRecordsCleanupOptions) normalized() SessionRecordsCleanupOptions {
	if o.Interval <= 0 {
		o.Interval = DefaultSessionRecordsCleanupInterval
	}
	if o.TTL <= 0 {
		o.TTL = DefaultSessionRecordTTL
	}
	if o.MaxPerUser <= 0 {
		o.MaxPerUser = DefaultSessionRecordMaxPerUser
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	return o
}

// cleanupSessionRecords is replaceable in tests so the WARN path can be
// exercised deterministically on every platform.
var cleanupSessionRecords = runtime.CleanupSessionRecords

// RunSessionRecordsCleanup 启动时立即清理一次，之后按 Interval 周期执行。
// 循环绑定 ctx，ctx 取消后返回。失败只以 WARN 日志记录 cleaner 与计数，
// 不输出路径或 session ID。
func RunSessionRecordsCleanup(ctx context.Context, opts SessionRecordsCleanupOptions) {
	opts = opts.normalized()
	if opts.BaseDir == "" {
		return
	}
	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		removed, failed := cleanupSessionRecords(opts.BaseDir, time.Now().UTC(), opts.TTL, opts.MaxPerUser)
		if failed > 0 {
			opts.Logf("WARN 维护清理存在失败 cleaner=session_records removed=%d failed=%d", removed, failed)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
