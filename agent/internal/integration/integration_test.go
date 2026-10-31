package integration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
	"github.com/UzJu/Axivow/agent/internal/adapter/workbuddy"
)

func TestRegistryRegisterGetList(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(NewClaudeCode()); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := reg.Register(NewClaudeCode()); err == nil {
		t.Fatal("重复注册应失败")
	}
	got, ok := reg.Get(adapter.ProductID("claude-code"))
	if !ok || got == nil {
		t.Fatal("应能按产品 ID 取回 adapter")
	}
	ids := reg.List()
	if len(ids) != 1 || ids[0] != "claude-code" {
		t.Fatalf("List = %v", ids)
	}
}

func TestDefaultAdaptersIncludesClaudeAndCodex(t *testing.T) {
	reg := DefaultAdapters()
	for _, id := range []adapter.ProductID{"claude-code", "codex"} {
		agentAdapter, ok := reg.Get(id)
		if !ok || agentAdapter == nil {
			t.Fatalf("默认注册表缺少产品 %q", id)
		}
		if agentAdapter.Descriptor().ID != id {
			t.Fatalf("产品 ID = %q", agentAdapter.Descriptor().ID)
		}
	}
	codexAdapter, ok := reg.Get("codex")
	if !ok {
		t.Fatal("默认注册表缺少 codex")
	}
	if _, ok := codexAdapter.(HookHandler); !ok {
		t.Fatal("Codex 应实现 HookHandler")
	}
	claudeAdapter, ok := reg.Get("claude-code")
	if !ok {
		t.Fatal("默认注册表缺少 claude-code")
	}
	if _, ok := claudeAdapter.(HookHandler); !ok {
		t.Fatal("Claude Code 应实现 HookHandler")
	}
}

func TestClaudeCodeDescriptorAndDiscovery(t *testing.T) {
	a := NewClaudeCode()
	d := a.Descriptor()
	if d.ID != "claude-code" || d.Version == "" {
		t.Fatalf("descriptor = %+v", d)
	}
	if a.InstanceID(t.TempDir()) == "" {
		t.Fatal("InstanceID 不能为空")
	}
	snap := a.Discover(context.Background(), t.TempDir(), nil)
	if snap.ObservedAt.IsZero() {
		t.Fatal("Discover 应设置观察时间")
	}
	if snap.SourceScope != "claude-code" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
}

func TestCodexDescriptorAndDiscovery(t *testing.T) {
	a := NewCodex()
	d := a.Descriptor()
	if d.ID != "codex" || d.Version == "" {
		t.Fatalf("descriptor = %+v", d)
	}
	home := t.TempDir()
	if a.InstanceID(home) == "" {
		t.Fatal("InstanceID 不能为空")
	}
	snap := a.Discover(context.Background(), home, nil)
	if snap.ObservedAt.IsZero() {
		t.Fatal("Discover 应设置观察时间")
	}
	if snap.SourceScope != "codex" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
}

func TestInstanceIDsDifferPerProductAndHome(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	if NewClaudeCode().InstanceID(homeA) == NewClaudeCode().InstanceID(homeB) {
		t.Fatal("不同 home 的 Claude InstanceID 不应相同")
	}
	if NewCodex().InstanceID(homeA) == NewCodex().InstanceID(homeB) {
		t.Fatal("不同 home 的 Codex InstanceID 不应相同")
	}
	if NewClaudeCode().InstanceID(homeA) == NewCodex().InstanceID(homeA) {
		t.Fatal("同一 home 下不同产品 InstanceID 不应相同")
	}
}

func TestCodexPathsUseHooksFileAndOwnStateFile(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	paths := NewCodex().Paths(home, stateDir)
	if paths.SettingsPath != filepath.Join(home, ".codex", "hooks.json") {
		t.Fatalf("SettingsPath = %q", paths.SettingsPath)
	}
	if paths.ProductStatePath != filepath.Join(stateDir, "codex-integration.json") {
		t.Fatalf("ProductStatePath = %q", paths.ProductStatePath)
	}
}

func TestCodexInstallAndUninstallManageHooksAndState(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	a := NewCodex()
	paths := a.Paths(home, stateDir)
	opts := InstallOptions{
		Home:                    home,
		ExePath:                 "/opt/axivow/axivow-agent",
		AxivowConfigPath:        "/etc/axivow/agent.yaml",
		SettingsPath:            paths.SettingsPath,
		ProductStatePath:        paths.ProductStatePath,
		HookTimeoutSeconds:      8,
		HookTimeoutShortSeconds: 2,
	}
	if err := a.Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}

	hooksData, err := os.ReadFile(paths.SettingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hooksData), "--managed-by axivow") {
		t.Fatal("hooks.json 缺少 Axivow 所有权标记")
	}
	if !strings.Contains(string(hooksData), `"timeout": 8`) {
		t.Fatalf("hooks.json 未使用配置的普通超时: %s", hooksData)
	}

	stateData, err := os.ReadFile(paths.ProductStatePath)
	if err != nil {
		t.Fatal(err)
	}
	var state codex.IntegrationState
	if err := json.Unmarshal(stateData, &state); err != nil {
		t.Fatal(err)
	}
	if !state.TrustRequired || state.HooksHash == "" || state.Integrity != "ok" || state.Mode != "hooks" {
		t.Fatalf("状态文件字段错误: %+v", state)
	}
	if got, err := codex.VerifyHooks(paths.SettingsPath, state.HooksHash); err != nil || got != "ok" {
		t.Fatalf("安装后完整性 = %q/%v，期望 ok", got, err)
	}

	if err := a.Uninstall(UninstallOptions{
		Home:             home,
		ExePath:          opts.ExePath,
		AxivowConfigPath: opts.AxivowConfigPath,
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	hooksData, err = os.ReadFile(paths.SettingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(hooksData), "--managed-by axivow") {
		t.Fatalf("卸载后 hooks.json 仍含自有条目: %s", hooksData)
	}
	if _, err := os.Stat(paths.ProductStatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("卸载后状态文件应删除: %v", err)
	}
}

func TestCodexInstallRejectedWhenHooksDisabled(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("[features]\nhooks = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := NewCodex()
	paths := a.Paths(home, filepath.Join(home, ".axivow"))
	err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
	})
	var disabled *codex.HooksDisabledError
	if !errors.As(err, &disabled) {
		t.Fatalf("Install 错误 = %v，期望 HooksDisabledError", err)
	}
	if _, err := os.Stat(paths.SettingsPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("被拒绝时不应写 hooks.json: %v", err)
	}
	if _, err := os.Stat(paths.ProductStatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("被拒绝时不应写状态文件: %v", err)
	}
}

func TestDefaultAdaptersIncludeWorkBuddy(t *testing.T) {
	r := DefaultAdapters()
	if _, ok := r.Get(adapter.ProductID("workbuddy")); !ok {
		t.Fatal("workbuddy adapter not registered")
	}
}

func TestWorkBuddyHookHandlerPresent(t *testing.T) {
	a, ok := DefaultAdapters().Get(adapter.ProductID("workbuddy"))
	if !ok {
		t.Fatal("missing adapter")
	}
	if _, ok := HookHandlerFor(a); !ok {
		t.Fatal("workbuddy must implement HookHandler")
	}
}

func TestWorkBuddyDescriptorAndDiscovery(t *testing.T) {
	a := NewWorkBuddy()
	d := a.Descriptor()
	if d.ID != "workbuddy" || d.Version == "" {
		t.Fatalf("descriptor = %+v", d)
	}
	home := t.TempDir()
	if a.InstanceID(home) == "" {
		t.Fatal("InstanceID 不能为空")
	}
	snap := a.Discover(context.Background(), home, nil)
	if snap.ObservedAt.IsZero() {
		t.Fatal("Discover 应设置观察时间")
	}
	if snap.SourceScope != "workbuddy" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
}

func TestWorkBuddyPathsUseExistingDataRootOrDefault(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	paths := NewWorkBuddy().Paths(home, stateDir)
	if want := filepath.Join(home, ".workbuddy", "settings.json"); paths.SettingsPath != want {
		t.Fatalf("未安装时 SettingsPath = %q，期望 %q", paths.SettingsPath, want)
	}
	if want := filepath.Join(stateDir, "workbuddy-integration.json"); paths.ProductStatePath != want {
		t.Fatalf("ProductStatePath = %q，期望 %q", paths.ProductStatePath, want)
	}

	if err := os.MkdirAll(filepath.Join(home, ".workbuddy-ai"), 0o700); err != nil {
		t.Fatal(err)
	}
	paths = NewWorkBuddy().Paths(home, stateDir)
	if want := filepath.Join(home, ".workbuddy-ai", "settings.json"); paths.SettingsPath != want {
		t.Fatalf("已存在的国际版数据根 SettingsPath = %q，期望 %q", paths.SettingsPath, want)
	}
}

func TestWorkBuddyInstallAndUninstallManageHooksAndState(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".workbuddy"), 0o700); err != nil {
		t.Fatal(err)
	}
	a := NewWorkBuddy()
	paths := a.Paths(home, filepath.Join(home, ".axivow"))
	opts := InstallOptions{
		Home:               home,
		ExePath:            "/opt/axivow/axivow-agent",
		AxivowConfigPath:   "/etc/axivow/agent.yaml",
		SettingsPath:       paths.SettingsPath,
		ProductStatePath:   paths.ProductStatePath,
		HookTimeoutSeconds: 7,
	}
	if err := a.Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}

	settingsData, err := os.ReadFile(paths.SettingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(settingsData), workbuddy.ManagedHookMarker) {
		t.Fatalf("settings.json 缺少 Axivow 所有权标记: %s", settingsData)
	}
	if !strings.Contains(string(settingsData), "--agent workbuddy") {
		t.Fatalf("settings.json 缺少产品参数: %s", settingsData)
	}
	if !strings.Contains(string(settingsData), `"timeout": 7`) {
		t.Fatalf("settings.json 未使用配置的超时: %s", settingsData)
	}

	stateData, err := os.ReadFile(paths.ProductStatePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stateData), `"product": "workbuddy"`) || !strings.Contains(string(stateData), `"mode": "hooks"`) {
		t.Fatalf("状态文件字段错误: %s", stateData)
	}

	if err := a.Uninstall(UninstallOptions{
		Home:             home,
		ExePath:          opts.ExePath,
		AxivowConfigPath: opts.AxivowConfigPath,
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	settingsData, err = os.ReadFile(paths.SettingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(settingsData), workbuddy.ManagedHookMarker) {
		t.Fatalf("卸载后 settings.json 仍含自有条目: %s", settingsData)
	}
	if _, err := os.Stat(paths.ProductStatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("卸载后状态文件应删除: %v", err)
	}
}
