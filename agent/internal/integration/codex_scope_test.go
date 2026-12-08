package integration

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
)

// TestCodexSystemScopeRemovesUserLevelInstall 覆盖 scope=system 的 per-user
// 行为：helper 不写用户级 hooks，并清理旧的自有条目与安装状态，避免系统与
// 用户 hooks 叠加导致每个事件执行两次。
func TestCodexSystemScopeRemovesUserLevelInstall(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	a := &Codex{
		hooksAllowed:       allowAllHooks,
		binaryAvailable:    func(string) bool { return true },
		systemHooksManaged: func() (bool, error) { return false, nil },
	}
	a.ConfigureScope(codex.ScopeSystem)
	paths := a.Paths(home, stateDir)
	opts := InstallOptions{
		Home:                    home,
		ExePath:                 "/opt/axivow/axivow-agent",
		AxivowConfigPath:        "/etc/axivow/agent.yaml",
		SettingsPath:            paths.SettingsPath,
		ProductStatePath:        paths.ProductStatePath,
		HookTimeoutSeconds:      10,
		HookTimeoutShortSeconds: 3,
		CodexScope:              codex.ScopeSystem,
	}
	timeouts := codex.HookTimeouts{Normal: 10, Short: 3}
	if err := codex.InstallHooks(paths.SettingsPath, opts.ExePath, opts.AxivowConfigPath, timeouts); err != nil {
		t.Fatalf("准备用户级安装: %v", err)
	}
	if err := codex.WriteIntegrationState(paths.ProductStatePath, codex.NewIntegrationState(home, "old")); err != nil {
		t.Fatalf("准备安装状态: %v", err)
	}
	if err := codex.WriteRuntimeState(home, codex.RuntimeState{HooksHash: "old", TrustRequired: true}); err != nil {
		t.Fatalf("准备运行状态: %v", err)
	}

	// 系统 hooks 不存在时，helper 仍需清理残留的用户级条目；它从不写用户 hooks。
	if !a.NeedsInstall(opts) {
		t.Fatal("system scope 下残留用户级条目必须触发一次清理")
	}
	if err := a.Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if a.NeedsInstall(opts) {
		t.Fatal("清理且无系统 hooks 后应回到不安装的快速路径")
	}
	managed, err := codex.SystemHooksManaged(paths.SettingsPath)
	if err != nil {
		t.Fatalf("读取 hooks.json: %v", err)
	}
	if managed {
		t.Fatal("system scope 下必须删除旧的自有用户级 handler")
	}
	if _, err := os.Stat(paths.ProductStatePath); !os.IsNotExist(err) {
		t.Fatalf("system scope 下必须删除用户级安装状态: %v", err)
	}
	if _, err := os.Stat(codex.RuntimeStatePath(home)); !os.IsNotExist(err) {
		t.Fatalf("system scope 下必须删除旧用户级运行状态: %v", err)
	}
}

// TestCodexExistingSystemHooksSuppressUserInstall 覆盖安装脚本的真实顺序：
// 机器配置 scope=system 安装系统 hooks，但每个用户的 ~/.axivow/agent.yaml
// 没有 scope，默认 user。此时用户级 install 必须以系统 hooks 存在为准跳过，
// 并清理旧用户条目，否则系统与用户 hooks 会叠加执行两次。
func TestCodexExistingSystemHooksSuppressUserInstall(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	a := &Codex{
		hooksAllowed:       allowAllHooks,
		binaryAvailable:    func(string) bool { return true },
		systemHooksManaged: func() (bool, error) { return true, nil },
	}
	a.ConfigureScope("") // 用户 YAML 未配置 scope → user
	paths := a.Paths(home, stateDir)
	opts := InstallOptions{
		Home:                    home,
		ExePath:                 "/opt/axivow/axivow-agent",
		AxivowConfigPath:        "/etc/axivow/agent.yaml",
		SettingsPath:            paths.SettingsPath,
		ProductStatePath:        paths.ProductStatePath,
		HookTimeoutSeconds:      10,
		HookTimeoutShortSeconds: 3,
	}
	timeouts := codex.HookTimeouts{Normal: 10, Short: 3}
	if err := codex.InstallHooks(paths.SettingsPath, opts.ExePath, opts.AxivowConfigPath, timeouts); err != nil {
		t.Fatalf("准备用户级安装: %v", err)
	}
	if !a.NeedsInstall(opts) {
		t.Fatal("系统 hooks 已存在但仍有旧用户条目时必须触发一次清理")
	}
	if err := a.Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}
	managed, err := codex.SystemHooksManaged(paths.SettingsPath)
	if err != nil {
		t.Fatalf("读取 hooks.json: %v", err)
	}
	if managed {
		t.Fatal("系统 hooks 已存在时必须删除旧用户级 handler")
	}
	// 系统托管场景由 helper 补建运行状态文件，否则 hook:runtime 永远无法记录
	// 首个真实事件（root 安装器不写用户目录）。
	state, err := codex.ReadRuntimeState(home)
	if err != nil {
		t.Fatalf("系统 hooks 生效时必须补建运行状态文件: %v", err)
	}
	if state.TrustRequired {
		t.Fatalf("系统托管 hooks 不需要用户信任，trust_required 应为 false: %+v", state)
	}
	if a.NeedsInstall(opts) {
		t.Fatal("清理并补建运行状态后应回到不安装的快速路径")
	}
}

// TestCodexSystemScopeRestoresRuntimeState 覆盖 scope=system 下运行证据文件
// 被删除后的恢复：helper 必须触发一次 Install 补建，而不是每个周期都报告
// pending_review。
func TestCodexSystemScopeRestoresRuntimeState(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	a := &Codex{
		hooksAllowed:       allowAllHooks,
		binaryAvailable:    func(string) bool { return true },
		systemHooksManaged: func() (bool, error) { return true, nil },
	}
	a.ConfigureScope(codex.ScopeSystem)
	paths := a.Paths(home, stateDir)
	opts := InstallOptions{
		Home:                    home,
		ExePath:                 "/opt/axivow/axivow-agent",
		AxivowConfigPath:        "/etc/axivow/agent.yaml",
		SettingsPath:            paths.SettingsPath,
		ProductStatePath:        paths.ProductStatePath,
		HookTimeoutSeconds:      10,
		HookTimeoutShortSeconds: 3,
		CodexScope:              codex.ScopeSystem,
	}
	if !a.NeedsInstall(opts) {
		t.Fatal("运行状态文件缺失时必须触发一次补建")
	}
	if err := a.Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := os.Stat(codex.RuntimeStatePath(home)); err != nil {
		t.Fatalf("Install 后运行状态文件应存在: %v", err)
	}
	if a.NeedsInstall(opts) {
		t.Fatal("补建完成后不应重复安装")
	}
	// 已有事件证据必须保留。
	now := time.Now().UTC()
	if err := codex.WriteRuntimeState(home, codex.RuntimeState{LastHookEventAt: &now, TrustRequired: false}); err != nil {
		t.Fatal(err)
	}
	if err := a.Install(opts); err != nil {
		t.Fatal(err)
	}
	state, err := codex.ReadRuntimeState(home)
	if err != nil {
		t.Fatal(err)
	}
	if state.LastHookEventAt == nil {
		t.Fatal("补建不得清除已有 last_hook_event_at")
	}
}
