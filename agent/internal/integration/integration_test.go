package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/cline"
	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
	"github.com/UzJu/Axivow/agent/internal/runtime"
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
	for _, id := range []adapter.ProductID{"claude-code", "codex", "cline"} {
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

func TestClinePathsUseHooksDirAndOwnStateFile(t *testing.T) {
	home := t.TempDir()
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
	home := t.TempDir()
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
	home := t.TempDir()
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
