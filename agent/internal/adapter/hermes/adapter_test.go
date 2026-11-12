package hermes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestHermesDescriptor(t *testing.T) {
	d := New().Descriptor()
	if d.ID != "hermes" {
		t.Fatalf("ID = %q", d.ID)
	}
	if d.DisplayName != "Hermes" {
		t.Fatalf("DisplayName = %q", d.DisplayName)
	}
	if d.Lifecycle != adapter.LifecyclePreview {
		t.Fatalf("Lifecycle = %q", d.Lifecycle)
	}
	if d.Version != "0.1.0" {
		t.Fatalf("Version = %q", d.Version)
	}
}

func TestHermesInstanceIDStable(t *testing.T) {
	home := t.TempDir()
	first := HermesInstanceID(home)
	second := HermesInstanceID(home)
	if first == "" {
		t.Fatal("InstanceID 不能为空")
	}
	if first != second {
		t.Fatalf("同一 home 的 InstanceID 不应变化：%q != %q", first, second)
	}
	if !strings.HasPrefix(first, "hermes-") {
		t.Fatalf("InstanceID 应带 hermes- 前缀：%q", first)
	}
	if len(first) != len("hermes-")+16 {
		t.Fatalf("InstanceID 应为 hermes- + 16 位十六进制：%q", first)
	}
	if other := HermesInstanceID(t.TempDir()); other == first {
		t.Fatal("不同 home 的 InstanceID 不应相同")
	}
}

func TestHermesHomeHonorsEnvForCurrentUser(t *testing.T) {
	current, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	override := t.TempDir()
	t.Setenv("HERMES_HOME", override)
	if got := HermesHome(current); got != override {
		t.Fatalf("当前用户 home 应遵守 HERMES_HOME：%q，期望 %q", got, override)
	}
	// 其他用户的 home 不能被当前进程的 HERMES_HOME 污染。
	other := t.TempDir()
	want := filepath.Join(other, ".hermes")
	if runtime.GOOS == "windows" {
		want = filepath.Join(other, "AppData", "Local", "hermes")
	}
	if got := HermesHome(other); got != want {
		t.Fatalf("其他 home 的 HermesHome = %q，期望 %q", got, want)
	}
}

func TestHermesHomeFallsBackToUserDirectory(t *testing.T) {
	current, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_HOME", "")
	want := filepath.Join(current, ".hermes")
	if runtime.GOOS == "windows" {
		want = filepath.Join(current, "AppData", "Local", "hermes")
	}
	if got := HermesHome(current); got != want {
		t.Fatalf("HermesHome = %q，期望 %q", got, want)
	}
}

func TestHermesConfigPath(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(HermesHome(home), "config.yaml")
	if got := ConfigPath(home); got != want {
		t.Fatalf("ConfigPath = %q，期望 %q", got, want)
	}
}

func TestVersionPatternExtractsFirstSemanticVersion(t *testing.T) {
	out := "Hermes Agent v0.20.5 (2026.8.19) · build 12345"
	if got := versionPattern.FindString(out); got != "0.20.5" {
		t.Fatalf("versionPattern = %q，期望 0.20.5", got)
	}
}

func TestDetectVersionParsesStubBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("桩可执行脚本仅用于类 Unix 平台")
	}
	home := t.TempDir()
	// 清空 PATH 以强制走按 home 解析的候选路径，避免依赖真实安装。
	t.Setenv("PATH", "")
	writeStubHermes(t, home, "#!/bin/sh\necho 'Hermes Agent v0.20.5 (2026.8.19) · build 1'\n")

	version, reason := DetectVersion(home)
	if version != "0.20.5" {
		t.Fatalf("version = %q，reason = %q", version, reason)
	}
	if reason != "" {
		t.Fatalf("成功探测不应带原因：%q", reason)
	}
}

func TestDetectVersionFailureIncludesPathAndStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("桩可执行脚本仅用于类 Unix 平台")
	}
	home := t.TempDir()
	t.Setenv("PATH", "")
	stub := writeStubHermes(t, home, "#!/bin/sh\necho 'boom: config unreadable' >&2\nexit 3\n")

	version, reason := DetectVersion(home)
	if version != "" {
		t.Fatalf("失败时不应猜测版本：%q", version)
	}
	if !strings.Contains(reason, stub) {
		t.Fatalf("原因应包含实际使用的二进制路径 %q：%q", stub, reason)
	}
	if !strings.Contains(reason, "boom: config unreadable") {
		t.Fatalf("原因应包含 stderr 摘要：%q", reason)
	}
}

func writeStubHermes(t *testing.T, home, script string) string {
	t.Helper()
	path := filepath.Join(home, ".local", "bin", "hermes")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCapabilitiesReportsDiscoveryAndUnsupportedHooks(t *testing.T) {
	home := t.TempDir()
	// 清空 PATH 并提供一个输出中没有版本号的桩二进制：版本读取失败时安装与
	// 运行时都必须明确 unsupported，而不是猜测版本。
	t.Setenv("PATH", "")
	if runtime.GOOS != "windows" {
		writeStubHermes(t, home, "#!/bin/sh\necho 'Hermes Agent build unknown'\n")
	}
	byName := map[string]adapter.Capability{}
	for _, capability := range Capabilities(home) {
		byName[capability.Name] = capability
	}
	if got := byName["discovery:assets"]; got.State != adapter.CapabilitySupported {
		t.Fatalf("discovery:assets = %+v", got)
	}
	for _, name := range []string{"hook:runtime", "hook:install"} {
		got := byName[name]
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("%s 应报告 unsupported，得到 %+v", name, got)
		}
		if !strings.Contains(got.Reason, "无法读取 hermes --version") {
			t.Fatalf("%s 应说明版本读取失败，得到 %q", name, got.Reason)
		}
	}
	if _, ok := byName["hermes.version"]; !ok {
		t.Fatal("缺少 hermes.version 能力")
	}
}

func TestInstallWritesOnlyAxivowStateFile(t *testing.T) {
	home := t.TempDir()
	statePath := filepath.Join(home, ".axivow", "hermes-integration.json")
	if err := WriteIntegrationState(statePath, home); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Product string `json:"product"`
		Mode    string `json:"mode"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if state.Product != "hermes" || state.Mode != "discovery_only" {
		t.Fatalf("状态文件内容错误: %+v", state)
	}
	// Task 2 不触碰 Hermes 配置目录。
	if _, err := os.Stat(filepath.Join(home, ".hermes")); !os.IsNotExist(err) {
		t.Fatal("Install 不应创建或修改 ~/.hermes")
	}
	if err := RemoveIntegrationState(statePath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatal("卸载后状态文件应被删除")
	}
	// 重复卸载应幂等。
	if err := RemoveIntegrationState(statePath); err != nil {
		t.Fatal(err)
	}
}

// TestResolveHermesBinaryFindsWindowsNPMShim 用合成 home 验证 Windows 全局 npm
// 安装：守护进程 PATH 不含 %APPDATA%\npm，但 hermes.cmd 必须仍被发现。
func TestResolveHermesBinaryFindsWindowsNPMShim(t *testing.T) {
	// 清空 PATH，避免宿主机真实安装抢先命中 LookPath。
	t.Setenv("PATH", "")
	home := t.TempDir()
	shim := filepath.Join(home, "AppData", "Roaming", "npm", "hermes.cmd")
	if err := os.MkdirAll(filepath.Dir(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shim, []byte("@echo off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, reason := resolveHermesBinaryForOS(home, "windows")
	if path != shim || reason != "" {
		t.Fatalf("path = %q reason = %q，期望 %q", path, reason, shim)
	}
}
