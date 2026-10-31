package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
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

func TestDefaultAdaptersIncludesClaudeCodexAndCursor(t *testing.T) {
	reg := DefaultAdapters()
	for _, id := range []adapter.ProductID{"claude-code", "codex", "cursor"} {
		agentAdapter, ok := reg.Get(id)
		if !ok || agentAdapter == nil {
			t.Fatalf("默认注册表缺少产品 %q", id)
		}
		if agentAdapter.Descriptor().ID != id {
			t.Fatalf("产品 ID = %q", agentAdapter.Descriptor().ID)
		}
	}
	if got := len(reg.List()); got != 3 {
		t.Fatalf("默认注册表产品数量 = %d，want 3：%v", got, reg.List())
	}
	for _, id := range []adapter.ProductID{"codex", "cursor"} {
		agentAdapter, ok := reg.Get(id)
		if !ok {
			t.Fatalf("默认注册表缺少 %q", id)
		}
		if _, ok := agentAdapter.(HookHandler); ok {
			t.Fatalf("%q 首期不应实现 HookHandler", id)
		}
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

func TestCursorDescriptorAndDiscovery(t *testing.T) {
	a := NewCursor()
	d := a.Descriptor()
	if d.ID != "cursor" || d.Version == "" {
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
	if snap.SourceScope != "cursor" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
}

func TestCursorPathsAndStateOnlyInstall(t *testing.T) {
	home := t.TempDir()
	stateDir := t.TempDir()
	paths := NewCursor().Paths(home, stateDir)
	if want := filepath.Join(home, ".cursor", "hooks.json"); paths.SettingsPath != want {
		t.Fatalf("SettingsPath = %q, want %q", paths.SettingsPath, want)
	}
	if want := filepath.Join(stateDir, "cursor-integration.json"); paths.ProductStatePath != want {
		t.Fatalf("ProductStatePath = %q, want %q", paths.ProductStatePath, want)
	}

	if err := NewCursor().Install(InstallOptions{Home: home, ProductStatePath: paths.ProductStatePath}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	data, err := os.ReadFile(paths.ProductStatePath)
	if err != nil {
		t.Fatalf("读取集成状态: %v", err)
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("集成状态不是合法 JSON: %v", err)
	}
	for _, key := range []string{"product", "adapter_version", "product_version", "installed_at"} {
		if _, ok := state[key]; !ok {
			t.Fatalf("集成状态缺少字段 %q：%v", key, state)
		}
	}
	if state["product"] != "cursor" {
		t.Fatalf("product = %v", state["product"])
	}
	// 本任务不得创建 hooks.json 或任何项目文件。
	if _, err := os.Stat(paths.SettingsPath); !os.IsNotExist(err) {
		t.Fatalf("Install 不应写 hooks.json，stat err = %v", err)
	}

	if err := NewCursor().Uninstall(UninstallOptions{Home: home, ProductStatePath: paths.ProductStatePath}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := os.Stat(paths.ProductStatePath); !os.IsNotExist(err) {
		t.Fatalf("Uninstall 应删除集成状态，stat err = %v", err)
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
	if NewCursor().InstanceID(homeA) == NewCursor().InstanceID(homeB) {
		t.Fatal("不同 home 的 Cursor InstanceID 不应相同")
	}
	if NewClaudeCode().InstanceID(homeA) == NewCodex().InstanceID(homeA) {
		t.Fatal("同一 home 下不同产品 InstanceID 不应相同")
	}
	if NewCursor().InstanceID(homeA) == NewClaudeCode().InstanceID(homeA) ||
		NewCursor().InstanceID(homeA) == NewCodex().InstanceID(homeA) {
		t.Fatal("Cursor InstanceID 不应与 Claude/Codex 冲突")
	}
}
