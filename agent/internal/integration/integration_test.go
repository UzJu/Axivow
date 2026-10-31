package integration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
)

// fakeCodexVersion puts a stub `codex --version` first in PATH so version
// gating runs without a real Codex installation.
func fakeCodexVersion(t *testing.T, version string) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("fake codex 依赖 POSIX shell")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"codex-cli " + version + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// allowAllHooks bypasses managed-policy file reads so install tests never touch
// the host's /etc/codex (or %ProgramData%) policy files.
func allowAllHooks(string) error { return nil }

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

func TestDefaultAdaptersIncludesBuiltinProducts(t *testing.T) {
	reg := DefaultAdapters()
	for _, id := range []adapter.ProductID{"claude-code", "codex", "openclaw"} {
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
	openclawAdapter, ok := reg.Get("openclaw")
	if !ok {
		t.Fatal("默认注册表缺少 openclaw")
	}
	if _, ok := openclawAdapter.(HookHandler); !ok {
		t.Fatal("OpenClaw 应实现 HookHandler")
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

func TestOpenClawDescriptorAndDiscovery(t *testing.T) {
	a := NewOpenClaw()
	d := a.Descriptor()
	if d.ID != "openclaw" || d.DisplayName != "OpenClaw" || d.Version == "" {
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
	if snap.SourceScope != "openclaw" || snap.AgentProduct != "openclaw" {
		t.Fatalf("snapshot scope/product = %q/%q", snap.SourceScope, snap.AgentProduct)
	}
	if snap.Complete != true {
		t.Fatal("没有 OpenClaw 安装与配置时应报告完整的空发现")
	}
	if len(snap.Assets) != 0 {
		t.Fatalf("临时 home 不应发现资产，得到 %d", len(snap.Assets))
	}
}

func TestOpenClawPaths(t *testing.T) {
	home := t.TempDir()
	paths := NewOpenClaw().Paths(home, t.TempDir())
	if paths.SettingsPath == "" || paths.ProductStatePath == "" {
		t.Fatalf("paths = %+v", paths)
	}
	if filepath.Base(paths.SettingsPath) != "openclaw.json" {
		t.Fatalf("SettingsPath = %q", paths.SettingsPath)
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
	if NewOpenClaw().InstanceID(homeA) == NewOpenClaw().InstanceID(homeB) {
		t.Fatal("不同 home 的 OpenClaw InstanceID 不应相同")
	}
	if NewClaudeCode().InstanceID(homeA) == NewCodex().InstanceID(homeA) {
		t.Fatal("同一 home 下不同产品 InstanceID 不应相同")
	}
	if NewOpenClaw().InstanceID(homeA) == NewCodex().InstanceID(homeA) {
		t.Fatal("同一 home 下 OpenClaw 与 Codex InstanceID 不应相同")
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
	fakeCodexVersion(t, "0.124.0")
	stateDir := filepath.Join(home, ".axivow")
	a := &Codex{hooksAllowed: allowAllHooks}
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
	runtimeStatePath := codex.RuntimeStatePath(home)
	if _, err := os.Stat(runtimeStatePath); err != nil {
		t.Fatalf("安装应写入运行状态 %q: %v", runtimeStatePath, err)
	}
	// 卸载只能清理 Axivow 自有文件，不能碰用户其它 Codex 配置。
	keepPath := filepath.Join(home, ".codex", "user-keep.txt")
	if err := os.WriteFile(keepPath, []byte("user config"), 0o600); err != nil {
		t.Fatal(err)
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
	if _, err := os.Stat(runtimeStatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("卸载后运行状态应删除: %v", err)
	}
	if _, err := os.Stat(keepPath); err != nil {
		t.Fatalf("卸载不得删除用户 Codex 配置: %v", err)
	}
}

func TestCodexInstallRejectedWhenHooksDisabled(t *testing.T) {
	home := t.TempDir()
	fakeCodexVersion(t, "0.124.0")
	disabledErr := &codex.HooksDisabledError{Reason: "托管策略 allow_managed_hooks_only=true"}
	a := &Codex{hooksAllowed: func(string) error { return disabledErr }}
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

func TestCodexInstallRejectedBelowMinimumVersion(t *testing.T) {
	home := t.TempDir()
	fakeCodexVersion(t, "0.123.0")
	a := &Codex{hooksAllowed: allowAllHooks}
	paths := a.Paths(home, filepath.Join(home, ".axivow"))
	err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
	})
	if err == nil {
		t.Fatal("0.123.0 应拒绝安装 hooks")
	}
	for _, want := range []string{"0.123.0", "0.124.0"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误 = %v，缺少 %q", err, want)
		}
	}
	if _, statErr := os.Stat(paths.SettingsPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("版本不足时不应写 hooks.json: %v", statErr)
	}
	if _, statErr := os.Stat(paths.ProductStatePath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("版本不足时不应写状态文件: %v", statErr)
	}
}
