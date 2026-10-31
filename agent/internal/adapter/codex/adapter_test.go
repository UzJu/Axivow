package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestCapabilitiesReportsDiscoveryAndUnsupportedHooks(t *testing.T) {
	home := t.TempDir()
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
		if got.Reason == "" {
			t.Fatalf("%s 应说明原因", name)
		}
	}
	if _, ok := byName["codex.version"]; !ok {
		t.Fatal("缺少 codex.version 能力")
	}
}

func TestWriteIntegrationStateWritesOnlyAxivowStateFile(t *testing.T) {
	home := t.TempDir()
	statePath := filepath.Join(home, ".axivow", "codex-integration.json")
	state := NewIntegrationState(home, "abc123")
	state.InstalledAt = state.InstalledAt.UTC()
	if err := WriteIntegrationState(statePath, state); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var got IntegrationState
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Product != "codex" || got.Mode != "hooks" {
		t.Fatalf("状态文件内容错误: %+v", got)
	}
	if !got.TrustRequired || got.HooksHash != "abc123" || got.Integrity != "ok" {
		t.Fatalf("信任/完整性字段错误: %+v", got)
	}
	// 状态写入不应触碰 Codex 配置目录。
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Fatal("写状态不应创建或修改 ~/.codex")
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

func TestConfigPathUsesUserHome(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(home, ".codex", "config.toml")
	if got := ConfigPath(home); got != want {
		t.Fatalf("ConfigPath = %q，期望 %q", got, want)
	}
}
