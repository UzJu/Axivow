package main

// 每用户会话记录清理接线。
//
// Linux 主服务以 systemd ProtectHome=read-only 运行，无法删除用户
// ~/.axivow/sessions 下过期会话记录；该目录的清理由 per-user helper 以用户
// 身份接管。helper 的配置指向用户自己的 ~/.axivow，因此基础目录取
// EventSpoolPath 的父目录，保留参数与主服务维护清理保持一致。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
)

// startUserSessionRecordsCleanup 在 helper 进程中启动用户目录会话记录清理
// 循环：启动时立即清理一次，之后按 runtime.maintenance_interval_seconds
// 周期执行，ctx 取消（SIGTERM/SIGINT）后退出。清理失败只写 stderr WARN，
// 不上报覆盖缺口，与用户 spool 回收先例一致。
func startUserSessionRecordsCleanup(ctx context.Context, cfg config.Config) {
	baseDir := filepath.Dir(cfg.EventSpoolPath())
	if baseDir == "" || baseDir == "." {
		return
	}
	logf := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}
	go helper.RunSessionRecordsCleanup(ctx, helper.SessionRecordsCleanupOptions{
		BaseDir:    baseDir,
		Interval:   time.Duration(cfg.Runtime.MaintenanceIntervalSeconds) * time.Second,
		TTL:        time.Duration(cfg.State.SessionRecordTTLHours) * time.Hour,
		MaxPerUser: cfg.State.SessionRecordMaxPerUser,
		Logf:       logf,
	})
}
