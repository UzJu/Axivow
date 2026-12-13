package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/cline"
	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
	hermesadapter "github.com/UzJu/Axivow/agent/internal/adapter/hermes"
	"github.com/UzJu/Axivow/agent/internal/adapter/workbuddy"
	"github.com/UzJu/Axivow/agent/internal/runtime"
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
	for _, id := range []adapter.ProductID{"claude-code", "codex", "cline", "kilocode", "openclaw", "qoder", "qoder-cn"} {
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
	kiloAdapter, ok := reg.Get("kilocode")
	if !ok {
		t.Fatal("默认注册表缺少 kilocode")
	}
	if _, ok := kiloAdapter.(HookHandler); !ok {
		t.Fatal("Kilo Code 应实现 HookHandler")
	}
}

func TestDefaultAdaptersIncludesKiloCode(t *testing.T) {
	reg := DefaultAdapters()
	found := false
	for _, id := range reg.List() {
		if id == "kilocode" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("List() 缺少 kilocode: %v", reg.List())
	}
}

func TestKiloCodeImplementsHookHandler(t *testing.T) {
	handler, ok := HookHandlerFor(NewKiloCode())
	if !ok || handler == nil {
		t.Fatal("Kilo Code 应实现 HookHandler")
	}
}

func TestKiloInstallPaths(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	paths := NewKiloCode().Paths(home, stateDir)
	if paths.SettingsPath != "" {
		t.Fatalf("SettingsPath 必须为空（不修改 Kilo 自身配置），得到 %q", paths.SettingsPath)
	}
	if paths.ProductStatePath != filepath.Join(stateDir, "kilocode-install.json") {
		t.Fatalf("ProductStatePath = %q", paths.ProductStatePath)
	}
}

func TestKiloInstallUsesEventSpoolHelperState(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	pluginDir := filepath.Join(home, "kilo-plugin")
	configPath := writeKiloConfig(t, home, pluginDir)
	spoolHelper := filepath.Join(home, "spool", "helper.json")
	a := NewKiloCode()
	paths := a.Paths(home, stateDir)
	// 调用方（cmd 装配层）已把 helper.json 解析到事件 spool 目录；安装器必须
	// 使用该路径，而不是把它改回策略缓存/安装状态目录。
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          testAgentExePath(home),
		AxivowConfigPath: configPath,
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
		HelperStatePath:  spoolHelper,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(pluginDir, "axivow.js"))
	if err != nil {
		t.Fatalf("读取插件: %v", err)
	}
	wantState, err := json.Marshal(spoolHelper)
	if err != nil {
		t.Fatalf("编码 helper 路径: %v", err)
	}
	if !strings.Contains(string(content), string(wantState)) {
		t.Fatalf("插件未使用事件 spool 目录的 helper.json %q", spoolHelper)
	}
	cacheHelper, err := json.Marshal(filepath.Join(stateDir, "helper.json"))
	if err != nil {
		t.Fatalf("编码缓存 helper 路径: %v", err)
	}
	if strings.Contains(string(content), string(cacheHelper)) {
		t.Fatal("插件仍把 helper.json 放在安装状态目录")
	}
}

func TestKiloUninstallResolvesHelperFromEventSpool(t *testing.T) {
	home := t.TempDir()
	pluginDir := filepath.Join(home, "kilo-plugin")
	spoolPath := filepath.Join(home, "spool", "events.jsonl")
	configPath := writeKiloConfigWithSpool(t, home, pluginDir, spoolPath)
	a := NewKiloCode()
	// ProductStatePath 留空，由 helper.json 目录推导安装状态，验证 Uninstall
	// 也从配置的事件 spool 解析 helper 路径，而不是策略缓存目录。
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          testAgentExePath(home),
		AxivowConfigPath: configPath,
		HelperStatePath:  filepath.Join(filepath.Dir(spoolPath), "helper.json"),
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	installStatePath := filepath.Join(home, "spool", "kilocode-install.json")
	if _, err := os.Stat(installStatePath); err != nil {
		t.Fatalf("安装状态未写入事件 spool 目录: %v", err)
	}
	if err := a.Uninstall(UninstallOptions{
		Home:             home,
		ExePath:          testAgentExePath(home),
		AxivowConfigPath: configPath,
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	for _, path := range []string{filepath.Join(pluginDir, "axivow.js"), installStatePath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("卸载后仍存在 %s: %v", path, err)
		}
	}
}

func TestKiloCodeDescriptorAndDiscovery(t *testing.T) {
	a := NewKiloCode()
	d := a.Descriptor()
	if d.ID != "kilocode" || d.Version == "" {
		t.Fatalf("descriptor = %+v", d)
	}
	if a.InstanceID(t.TempDir()) == "" {
		t.Fatal("InstanceID 不能为空")
	}
	snap := a.Discover(context.Background(), t.TempDir(), nil)
	if snap.ObservedAt.IsZero() {
		t.Fatal("Discover 应设置观察时间")
	}
	if snap.SourceScope != "kilocode" || snap.AgentProduct != "kilocode" {
		t.Fatalf("SourceScope/AgentProduct = %q/%q", snap.SourceScope, snap.AgentProduct)
	}
	if !strings.HasPrefix(snap.ScanID, "kilocode-") {
		t.Fatalf("ScanID = %q，应以 kilocode- 开头", snap.ScanID)
	}
	// 空 home 的完整空发现与 VM 上已安装 Kilo 的发现都合法；这里只验证
	// 快照结构，不假设测试机的 PATH 状态。
}

func TestKiloCodeCapabilitiesHonestWithoutInstall(t *testing.T) {
	if goruntime.GOOS == "windows" {
		// Windows 默认插件目录来自 %AppData%；不隔离会把 runner 上
		// 真实存在的 Kilo 安装误判为本用例已安装。
		t.Setenv("AppData", filepath.Join(t.TempDir(), "AppData"))
	}
	caps := NewKiloCode().Capabilities(t.TempDir())
	states := map[string]adapter.CapabilityState{}
	for _, capability := range caps {
		states[capability.Name] = capability.State
	}
	for _, name := range []string{"hook:install", "hook:runtime"} {
		state, ok := states[name]
		if !ok {
			t.Fatalf("Capabilities 缺少 %q", name)
		}
		if state == adapter.CapabilitySupported {
			t.Fatalf("%s 在未安装插件时不得报告 supported", name)
		}
	}
}

func TestKiloInstallAndUninstallManageOwnedFiles(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	pluginDir := filepath.Join(home, "kilo-plugin")
	configPath := writeKiloConfig(t, home, pluginDir)
	a := NewKiloCode()
	paths := a.Paths(home, stateDir)
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          testAgentExePath(home),
		AxivowConfigPath: configPath,
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}

	pluginPath := filepath.Join(pluginDir, "axivow.js")
	content, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatalf("插件未写入: %v", err)
	}
	if !strings.Contains(string(content), "managed-by: axivow") {
		t.Fatal("插件缺少 Axivow 所有权标记")
	}
	if _, err := os.Stat(paths.ProductStatePath); err != nil {
		t.Fatalf("安装状态未写入: %v", err)
	}

	runtimeStatePath := filepath.Join(stateDir, "kilocode-runtime.json")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtimeStatePath, []byte(`{"product":"kilocode"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := a.Uninstall(UninstallOptions{
		Home:             home,
		ExePath:          testAgentExePath(home),
		AxivowConfigPath: configPath,
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	for _, path := range []string{pluginPath, paths.ProductStatePath, runtimeStatePath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("卸载后仍存在 %s: %v", path, err)
		}
	}
}

func TestKiloUninstallFallsBackToInstallStateWithoutConfig(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	pluginDir := filepath.Join(home, "kilo-plugin")
	configPath := writeKiloConfig(t, home, pluginDir)
	a := NewKiloCode()
	paths := a.Paths(home, stateDir)
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          testAgentExePath(home),
		AxivowConfigPath: configPath,
		ProductStatePath: paths.ProductStatePath,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}

	// 远程卸载路径不一定还能读到 YAML；安装状态记录的 pluginPath 必须让卸载
	// 仍然删除 Axivow 自有插件。
	missingConfig := filepath.Join(home, "missing-agent.yaml")
	if err := a.Uninstall(UninstallOptions{
		Home:             home,
		AxivowConfigPath: missingConfig,
		ProductStatePath: paths.ProductStatePath,
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "axivow.js")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("无配置时未删除插件: %v", err)
	}
	if _, err := os.Stat(paths.ProductStatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("无配置时未删除安装状态: %v", err)
	}
}

// writeKiloConfig writes a minimal valid Agent config that only overrides the
// Kilo plugin directory, so Install uses a temp path instead of ~/.config/kilo.
func writeKiloConfig(t *testing.T, home, pluginDir string) string {
	t.Helper()
	body := "backend:\n" +
		"  endpoint: \"http://127.0.0.1:8080\"\n" +
		"  grpc_addr: \"127.0.0.1:9443\"\n" +
		"state:\n" +
		"  identity_dir: \"identity\"\n" +
		"  policy_cache_file: \"policy.json\"\n" +
		"  event_spool_file: \"events.jsonl\"\n" +
		"integrations:\n" +
		"  kilocode:\n" +
		"    plugin_dir: " + yamlQuote(pluginDir) + "\n"
	path := filepath.Join(home, "agent.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("写入 Kilo 配置: %v", err)
	}
	return path
}

// writeKiloConfigWithSpool writes a Kilo config whose event spool lives outside
// the policy cache directory, so helper.json resolution is observable.
func writeKiloConfigWithSpool(t *testing.T, home, pluginDir, spoolPath string) string {
	t.Helper()
	body := "backend:\n" +
		"  endpoint: \"http://127.0.0.1:8080\"\n" +
		"  grpc_addr: \"127.0.0.1:9443\"\n" +
		"state:\n" +
		"  identity_dir: " + yamlQuote(filepath.Join(home, "identity")) + "\n" +
		"  policy_cache_file: " + yamlQuote(filepath.Join(home, "policy", "policy.json")) + "\n" +
		"  event_spool_file: " + yamlQuote(spoolPath) + "\n" +
		"integrations:\n" +
		"  kilocode:\n" +
		"    plugin_dir: " + yamlQuote(pluginDir) + "\n"
	path := filepath.Join(home, "agent.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("写入 Kilo 配置: %v", err)
	}
	return path
}

// yamlQuote 用 JSON 转义生成 YAML 双引号标量；Windows 路径中的反斜杠
// 若直接拼进双引号会被 YAML 当成转义序列。
func yamlQuote(value string) string {
	return strconv.Quote(value)
}

// testAgentExePath 返回一个当前平台绝对路径，供安装器校验使用。
func testAgentExePath(home string) string {
	name := "axivow-agent"
	if goruntime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(home, "bin", name)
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
	if NewHermes().InstanceID(homeA) == NewHermes().InstanceID(homeB) {
		t.Fatal("不同 home 的 Hermes InstanceID 不应相同")
	}
	if NewClaudeCode().InstanceID(homeA) == NewCodex().InstanceID(homeA) {
		t.Fatal("同一 home 下不同产品 InstanceID 不应相同")
	}
	if NewOpenClaw().InstanceID(homeA) == NewCodex().InstanceID(homeA) {
		t.Fatal("同一 home 下 OpenClaw 与 Codex InstanceID 不应相同")
	}
	if NewHermes().InstanceID(homeA) == NewCodex().InstanceID(homeA) ||
		NewHermes().InstanceID(homeA) == NewClaudeCode().InstanceID(homeA) {
		t.Fatal("Hermes InstanceID 不应与其他产品相同")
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
	a := &Codex{hooksAllowed: allowAllHooks, systemHooksManaged: func() (bool, error) { return false, nil }}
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
	a := &Codex{hooksAllowed: func(string) error { return disabledErr }, systemHooksManaged: func() (bool, error) { return false, nil }}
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
	a := &Codex{hooksAllowed: allowAllHooks, systemHooksManaged: func() (bool, error) { return false, nil }}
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
	repo := filepath.Join(hermesadapter.HermesHome(home), "hermes-agent")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "VERSION"), []byte("0.23.6\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.Install(opts); err != nil {
		t.Fatalf("Hermes Install: %v", err)
	}
	data, err := os.ReadFile(opts.SettingsPath)
	if err != nil {
		t.Fatalf("读取 Hermes 配置: %v", err)
	}
	// VERSION=0.23.6：on_tool_start 是 1.0.0 新增事件，旧版本安装器不写入。
	expectedManaged := len(hermesadapter.ManagedEvents()) - 1
	if got := strings.Count(string(data), "--managed-by axivow"); got != expectedManaged {
		t.Fatalf("自有条目数量 = %d，期望 %d", got, expectedManaged)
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

// adapterWithoutHook 只嵌入 Adapter 接口，不提供 HandleHook，用来证明
// HookHandlerFor 的类型断言只对显式转发同步 Hook 的产品成立。
type adapterWithoutHook struct{ Adapter }

// TestHookHandlerForRequiresForwarding 断言默认注册表中的 Cline（与 Codex、
// Claude Code）都实现了 HookHandler，且没有转发的 adapter 不会被误判。
func TestHookHandlerForRequiresForwarding(t *testing.T) {
	reg := DefaultAdapters()
	for _, id := range []adapter.ProductID{"claude-code", "codex", "cline"} {
		agentAdapter, ok := reg.Get(id)
		if !ok {
			t.Fatalf("默认注册表缺少 %q", id)
		}
		if _, ok := HookHandlerFor(agentAdapter); !ok {
			t.Fatalf("%q 应实现 HookHandler（HandleHook 转发缺失）", id)
		}
	}
	if _, ok := HookHandlerFor(adapterWithoutHook{}); ok {
		t.Fatal("未实现 HandleHook 的 adapter 不应被识别为 HookHandler")
	}
}

// TestHookHandlerForClineForwards 断言 Cline 的 HandleHook 真正转发到
// cline.HandleHook：能解析事件且 observe 模式不输出决策。
func TestHookHandlerForClineForwards(t *testing.T) {
	agentAdapter, ok := DefaultAdapters().Get("cline")
	if !ok {
		t.Fatal("默认注册表缺少 cline")
	}
	handler, ok := HookHandlerFor(agentAdapter)
	if !ok {
		t.Fatal("Cline 未实现 HookHandler：integration.Cline 缺少 HandleHook 转发")
	}
	payload := `{"clineVersion":"4.1.26","hookName":"TaskStart","timestamp":"1761900002400",` +
		`"taskId":"task-integration-1","workspaceRoots":["/home/dev/acme-api"],` +
		`"userId":"user_test","model":{"provider":"anthropic","slug":"claude-sonnet-4-5"}}`
	var out bytes.Buffer
	if err := handler.HandleHook(strings.NewReader(payload), &out, runtime.DefaultObservePolicy(), "", "cline-int-test"); err != nil {
		t.Fatalf("Cline HandleHook: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("observe 模式不应输出决策: %q", out.String())
	}
}

func TestClineDescriptorAndDiscovery(t *testing.T) {
	a := NewCline()
	d := a.Descriptor()
	if d.ID != "cline" || d.Version != "0.1.0" || d.Lifecycle != adapter.LifecyclePreview {
		t.Fatalf("descriptor = %+v", d)
	}
	home := t.TempDir()
	if a.InstanceID(home) == "" {
		t.Fatal("InstanceID 不能为空")
	}
	snap := a.Discover(context.Background(), home, nil)
	if snap.ObservedAt.IsZero() || snap.SourceScope != "cline" {
		t.Fatalf("Discover 快照错误: %+v", snap)
	}
	if len(a.Capabilities(home)) == 0 {
		t.Fatal("Capabilities 不能为空")
	}
}

// clineTestHome 返回可解析 Cline 全局 Hook 目录的 home。Windows 上安装器
// 要求 Documents 已存在，否则按设计拒绝猜测路径。
func clineTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	if goruntime.GOOS == "windows" {
		if err := os.MkdirAll(filepath.Join(home, "Documents"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if goruntime.GOOS == "linux" {
		// Linux 的全局 Hook 目录按目标用户 XDG_DOCUMENTS_DIR 解析；固定一份
		// user-dirs.dirs，使断言在有无 xdg-user-dir 的主机上都指向
		// <home>/Documents。
		configDir := filepath.Join(home, ".config")
		if err := os.MkdirAll(configDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(configDir, "user-dirs.dirs"),
			[]byte("XDG_DOCUMENTS_DIR=\"$HOME/Documents\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestClinePathsUseHooksDirAndOwnStateFile(t *testing.T) {
	home := clineTestHome(t)
	stateDir := filepath.Join(home, ".axivow")
	paths := NewCline().Paths(home, stateDir)
	if paths.SettingsPath != filepath.Join(home, "Documents", "Cline", "Hooks") {
		t.Fatalf("SettingsPath = %q", paths.SettingsPath)
	}
	if paths.ProductStatePath != filepath.Join(stateDir, "cline-integration.json") {
		t.Fatalf("ProductStatePath = %q", paths.ProductStatePath)
	}
}

func TestClineInstallAndUninstallRoundTrip(t *testing.T) {
	home := clineTestHome(t)
	// 安装器只在产品已安装时写 Hook：用扩展目录构造 VS Code 安装证据。
	extDir := filepath.Join(home, ".vscode", "extensions", "saoudrizwan.claude-dev-4.1.26")
	if err := os.MkdirAll(extDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(home, ".axivow")
	a := NewCline()
	paths := a.Paths(home, stateDir)
	opts := InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
		InstallScope:     "global",
	}
	if err := a.Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}
	entries, err := os.ReadDir(paths.SettingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(cline.ManagedHookEvents()) {
		t.Fatalf("安装脚本数 = %d", len(entries))
	}
	if _, err := os.Stat(paths.ProductStatePath); err != nil {
		t.Fatalf("状态文件应存在: %v", err)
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
	if _, err := os.Stat(paths.ProductStatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("状态文件应删除: %v", err)
	}
}

func TestClineInstallHonorsManageHooksEnabled(t *testing.T) {
	home := clineTestHome(t)
	// 安装器只在产品已安装时写 Hook：用扩展目录构造 VS Code 安装证据。
	extDir := filepath.Join(home, ".vscode", "extensions", "saoudrizwan.claude-dev-4.1.26")
	if err := os.MkdirAll(extDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(home, ".axivow")
	statePath := cline.GlobalStatePath(home)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte(`{"hooksEnabled": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := NewCline()
	paths := a.Paths(home, stateDir)
	if err := a.Install(InstallOptions{
		Home:               home,
		ExePath:            "/opt/axivow/axivow-agent",
		AxivowConfigPath:   "/etc/axivow/agent.yaml",
		SettingsPath:       paths.SettingsPath,
		ProductStatePath:   paths.ProductStatePath,
		InstallScope:       "global",
		ManageHooksEnabled: true,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if enabled, known := cline.ReadHooksEnabled(home); !known || !enabled {
		t.Fatalf("hooksEnabled 应为 true/known，得到 %v/%v", enabled, known)
	}
	if err := a.Uninstall(UninstallOptions{
		Home: home, ProductStatePath: paths.ProductStatePath,
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if enabled, known := cline.ReadHooksEnabled(home); !known || enabled {
		t.Fatalf("卸载应恢复 false/known，得到 %v/%v", enabled, known)
	}
}
