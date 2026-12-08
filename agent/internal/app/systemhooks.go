package app

import (
	"os"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/integration"
)

// ensureSystemCodexHooks 在 integrations.codex.scope=system 且以 root 运行时，
// 后台幂等补装 /etc/codex/hooks.json。平台升级重启后若 systemd/LaunchDaemon
// 仍允许写 /etc/codex，这一步会自动修复被删除或过期的系统 hooks。失败只记录
// 日志并继续启动，不影响 Agent 自身运行。
func (a *App) ensureSystemCodexHooks() {
	scope := a.config.Integrations.Codex.Scope
	if !integration.IsSystemScope(scope) {
		return
	}
	if err := integration.CodexSystemHooksSupported(); err != nil {
		a.logger.Warn("integrations.codex.scope=system 在当前平台不受支持；系统托管 hooks 未安装", "error", err)
		return
	}
	if !processIsRoot() {
		a.logger.Warn("integrations.codex.scope=system 但 Agent 不是以 root 运行；跳过系统托管 hooks 自动安装")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		a.logger.Warn("无法解析 axivow-agent 可执行文件路径，跳过 Codex 系统托管 hooks 自动安装", "error", err)
		return
	}
	exePath, err := filepath.Abs(exe)
	if err != nil {
		a.logger.Warn("无法解析 axivow-agent 绝对路径，跳过 Codex 系统托管 hooks 自动安装", "error", err)
		return
	}
	normal := a.config.Integrations.Codex.HookTimeoutSeconds
	short := a.config.Integrations.Codex.HookTimeoutShortSeconds
	go func() {
		if err := integration.EnsureCodexSystemHooks(scope, exePath, normal, short); err != nil {
			a.logger.Warn("Codex 系统托管 hooks 自动补装失败；可运行 axivow-agent system-install 修复", "error", err)
		}
	}()
}
