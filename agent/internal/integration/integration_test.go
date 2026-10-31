package integration

import (
	"context"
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
	if _, ok := codexAdapter.(HookHandler); ok {
		t.Fatal("Codex 首期不应实现 HookHandler")
	}
	openclawAdapter, ok := reg.Get("openclaw")
	if !ok {
		t.Fatal("默认注册表缺少 openclaw")
	}
	if _, ok := openclawAdapter.(HookHandler); ok {
		t.Fatal("OpenClaw 桥接协议实现前不应声明 HookHandler")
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
