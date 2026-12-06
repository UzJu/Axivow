//go:build darwin || windows

package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

// runUserRepair periodically runs the all-users integration pass as a child
// process. Linux does not use this loop: its long-running service is sandboxed
// with ProtectHome=read-only, so a separate systemd timer runs the same command.
func (a *App) runUserRepair(ctx context.Context) {
	if !a.config.Integrations.InstallAllUsers {
		return
	}
	if !processIsRoot() {
		if a.logger != nil {
			a.logger.Warn("integrations.install_all_users 已启用，但 Agent 不是以 root/管理员运行；跳过全用户修复")
		}
		return
	}
	interval := time.Duration(a.config.Integrations.UserRepairInterval()) * time.Second
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	run := func() {
		exe, err := os.Executable()
		if err != nil {
			if a.logger != nil {
				a.logger.Warn("无法解析 axivow-agent 路径，跳过全用户修复", "error", err)
			}
			return
		}
		cmd := exec.CommandContext(ctx, exe, "install", "--all-users", "--if-due", "--config", a.configPath)
		var stderr bytes.Buffer
		cmd.Stdout = nil
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				return
			}
			if a.logger != nil {
				a.logger.Warn("全用户集成修复失败", "error", err, "stderr", truncateLog(stderr.String(), 512))
			}
		}
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func truncateLog(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
