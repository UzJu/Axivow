package integration

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	hermesadapter "github.com/UzJu/Axivow/agent/internal/adapter/hermes"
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
	if _, ok := codexAdapter.(HookHandler); ok {
		t.Fatal("Codex 首期不应实现 HookHandler")
	}
	claudeAdapter, ok := reg.Get("claude-code")
	if !ok {
		t.Fatal("默认注册表缺少 claude-code")
	}
	if _, ok := claudeAdapter.(HookHandler); !ok {
		t.Fatal("Claude Code 应实现 HookHandler")
	}
}

func TestDefaultAdaptersIncludesHermes(t *testing.T) {
	reg := DefaultAdapters()
	agentAdapter, ok := reg.Get("hermes")
	if !ok || agentAdapter == nil {
		t.Fatal("默认注册表缺少产品 \"hermes\"")
	}
	if agentAdapter.Descriptor().ID != "hermes" {
		t.Fatalf("产品 ID = %q", agentAdapter.Descriptor().ID)
	}
	// Task 5 起 Hermes 通过集成层实现同步 shell hook 处理。
	if _, ok := agentAdapter.(HookHandler); !ok {
		t.Fatal("Hermes 应实现 HookHandler")
	}
	if _, ok := agentAdapter.(HookGapRecorder); !ok {
		t.Fatal("Hermes 应实现 HookGapRecorder")
	}
}

func TestHermesDescriptorAndDiscovery(t *testing.T) {
	a := NewHermes()
	d := a.Descriptor()
	if d.ID != "hermes" || d.Version == "" {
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
	if snap.SourceScope != "hermes" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
	paths := a.Paths(home, filepath.Join(home, ".axivow"))
	if paths.SettingsPath != hermesadapter.ConfigPath(home) {
		t.Fatalf("SettingsPath = %q", paths.SettingsPath)
	}
	if paths.ProductStatePath != filepath.Join(home, ".axivow", "hermes-integration.json") {
		t.Fatalf("ProductStatePath = %q", paths.ProductStatePath)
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
	if NewHermes().InstanceID(homeA) == NewHermes().InstanceID(homeB) {
		t.Fatal("不同 home 的 Hermes InstanceID 不应相同")
	}
	if NewClaudeCode().InstanceID(homeA) == NewCodex().InstanceID(homeA) {
		t.Fatal("同一 home 下不同产品 InstanceID 不应相同")
	}
	if NewHermes().InstanceID(homeA) == NewCodex().InstanceID(homeA) ||
		NewHermes().InstanceID(homeA) == NewClaudeCode().InstanceID(homeA) {
		t.Fatal("Hermes InstanceID 不应与其他产品相同")
	}
}

// hermesInstallOptions 在临时 home 中构造一次 Hermes 安装输入。
func hermesInstallOptions(home string, enabled bool) (Adapter, InstallOptions) {
	a := NewHermes()
	paths := a.Paths(home, filepath.Join(home, ".axivow"))
	return a, InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
		Hooks: HookSettings{
			Enabled:        enabled,
			TimeoutSeconds: 10,
			FailClosed:     true,
		},
	}
}

// TestHermesPathsUsePerUserState 是 R19 的 seam 回归：无论 daemon 的 state 目录
// 是什么，安装、helper 与能力探测都必须使用同一个每用户状态文件。
func TestHermesPathsUsePerUserState(t *testing.T) {
	home := t.TempDir()
	a, opts := hermesInstallOptions(home, true)
	paths := a.Paths(home, "/custom/root-state")
	wantState := hermesadapter.DefaultStatePath(home)
	if paths.ProductStatePath != wantState {
		t.Fatalf("ProductStatePath = %q，期望每用户路径 %q", paths.ProductStatePath, wantState)
	}
	opts.SettingsPath = paths.SettingsPath
	opts.ProductStatePath = paths.ProductStatePath
	if err := a.Install(opts); err != nil {
		t.Fatalf("Hermes Install: %v", err)
	}

	state, err := hermesadapter.ReadIntegrationState(wantState)
	if err != nil {
		t.Fatalf("安装应写入每用户状态文件: %v", err)
	}
	if state.CommandsHash == "" {
		t.Fatal("安装状态应记录 commands_hash")
	}

	byName := map[string]adapter.Capability{}
	for _, capability := range a.Capabilities(home) {
		byName[capability.Name] = capability
	}
	integrity := byName["hook:integrity"]
	if integrity.State != adapter.CapabilitySupported {
		t.Fatalf("Capabilities 应读取同一状态文件，integrity = %+v", integrity)
	}
	if integrity.Reason != "配置完整" {
		t.Fatalf("integrity reason = %q，期望 配置完整", integrity.Reason)
	}
}

func TestHermesInstallWritesManagedHooks(t *testing.T) {
	home := t.TempDir()
	a, opts := hermesInstallOptions(home, true)
	if err := a.Install(opts); err != nil {
		t.Fatalf("Hermes Install: %v", err)
	}
	data, err := os.ReadFile(opts.SettingsPath)
	if err != nil {
		t.Fatalf("读取 Hermes 配置: %v", err)
	}
	if got := strings.Count(string(data), "--managed-by axivow"); got != len(hermesadapter.ManagedEvents()) {
		t.Fatalf("自有条目数量 = %d，期望 %d", got, len(hermesadapter.ManagedEvents()))
	}
	if got := strings.Count(string(data), "fail_closed: true"); got != 1 {
		t.Fatalf("fail_closed 条目数量 = %d，期望 1（仅 pre_tool_call）", got)
	}
	if _, err := os.Stat(opts.ProductStatePath); err != nil {
		t.Fatalf("集成状态文件未写入: %v", err)
	}
}

func TestHermesUninstallRemovesManagedHooks(t *testing.T) {
	home := t.TempDir()
	a, opts := hermesInstallOptions(home, true)
	if err := a.Install(opts); err != nil {
		t.Fatalf("Hermes Install: %v", err)
	}
	if err := a.Uninstall(UninstallOptions{
		Home:             home,
		ExePath:          opts.ExePath,
		AxivowConfigPath: opts.AxivowConfigPath,
		SettingsPath:     opts.SettingsPath,
		ProductStatePath: opts.ProductStatePath,
	}); err != nil {
		t.Fatalf("Hermes Uninstall: %v", err)
	}
	data, err := os.ReadFile(opts.SettingsPath)
	if err != nil {
		t.Fatalf("读取 Hermes 配置: %v", err)
	}
	if strings.Contains(string(data), "--managed-by axivow") {
		t.Fatal("卸载后仍存在自有条目")
	}
	if _, err := os.Stat(opts.ProductStatePath); !os.IsNotExist(err) {
		t.Fatal("卸载后集成状态文件应被删除")
	}
}

func TestHermesInstallDisabledDoesNotTouchConfig(t *testing.T) {
	home := t.TempDir()
	a, opts := hermesInstallOptions(home, false)
	if err := a.Install(opts); err != nil {
		t.Fatalf("Hermes Install: %v", err)
	}
	if _, err := os.Stat(opts.SettingsPath); !os.IsNotExist(err) {
		t.Fatal("enabled=false 时不得创建或修改 Hermes 配置")
	}
	if _, err := os.Stat(opts.ProductStatePath); err != nil {
		t.Fatalf("集成状态文件未写入: %v", err)
	}
}

// TestHermesInstallDisabledRemovesManagedHooks 验证 enabled=false 不会留下仍在
// 采集的 Axivow 条目：启用安装后再禁用安装，必须移除自有条目、保留用户 hook 与
// hooks.outbound，并让集成状态与能力上报体现禁用事实。
func TestHermesInstallDisabledRemovesManagedHooks(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("桩 hermes 脚本只在类 Unix 平台可用")
	}
	home := t.TempDir()
	// 版本探测只看到桩二进制，避免测试依赖主机是否安装 Hermes。
	t.Setenv("PATH", "")
	stub := filepath.Join(home, ".local", "bin", "hermes")
	if err := os.MkdirAll(filepath.Dir(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stub, []byte("#!/bin/sh\necho 'Hermes Agent v0.22.5 (2026.9.24)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a, opts := hermesInstallOptions(home, true)
	userConfig := `# Hermes 用户配置
custom_providers:
  local:
    base_url: "http://127.0.0.1:1234"
hooks:
  outbound:
    enabled: false
  pre_tool_call:
    - command: "/usr/local/bin/user-hook pre"
      timeout: 5
`
	if err := os.MkdirAll(filepath.Dir(opts.SettingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opts.SettingsPath, []byte(userConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := a.Install(opts); err != nil {
		t.Fatalf("启用安装失败: %v", err)
	}
	if data, err := os.ReadFile(opts.SettingsPath); err != nil {
		t.Fatal(err)
	} else if !strings.Contains(string(data), hermesadapter.ManagedHookMarker) {
		t.Fatal("启用安装应写入自有条目")
	}

	disabled := opts
	disabled.Hooks.Enabled = false
	if err := a.Install(disabled); err != nil {
		t.Fatalf("禁用安装失败: %v", err)
	}
	data, err := os.ReadFile(opts.SettingsPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if strings.Contains(content, hermesadapter.ManagedHookMarker) {
		t.Fatal("enabled=false 后仍存在 Axivow 自有条目，Hook 会继续采集")
	}
	if !strings.Contains(content, "/usr/local/bin/user-hook pre") {
		t.Fatal("禁用安装删除了用户 pre_tool_call 条目")
	}
	if !strings.Contains(content, "outbound:") {
		t.Fatal("禁用安装删除了 hooks.outbound")
	}
	if !strings.Contains(content, "http://127.0.0.1:1234") {
		t.Fatal("禁用安装修改了用户 provider 配置")
	}

	state, err := hermesadapter.ReadIntegrationState(opts.ProductStatePath)
	if err != nil {
		t.Fatalf("读取集成状态失败: %v", err)
	}
	if state.Mode != "discovery_only" || state.CommandsHash != "" || state.Integrity != hermesadapter.HookStateMissing {
		t.Fatalf("禁用后集成状态未反映事实: %+v", state)
	}

	withSettings, ok := a.(CapabilitiesWithSettings)
	if !ok {
		t.Fatal("Hermes adapter 应实现 CapabilitiesWithSettings")
	}
	byName := map[string]adapter.Capability{}
	for _, capability := range withSettings.CapabilitiesWithSettings(home, HookSettings{Enabled: false}) {
		byName[capability.Name] = capability
	}
	if got := byName["hook:runtime"]; got.State != adapter.CapabilityUnsupported || !strings.Contains(got.Reason, "enabled=false") {
		t.Fatalf("禁用后 hook:runtime = %+v，期望 unsupported 且说明 enabled=false", got)
	}

	// 卸载与禁用安装都可重复执行，不得报错或再次改写用户内容。
	if err := a.Install(disabled); err != nil {
		t.Fatalf("再次禁用安装失败: %v", err)
	}
	if again, err := os.ReadFile(opts.SettingsPath); err != nil {
		t.Fatal(err)
	} else if string(again) != content {
		t.Fatal("重复的禁用安装改写了配置文件")
	}
}
