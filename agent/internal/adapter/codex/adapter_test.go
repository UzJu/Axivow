package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestCapabilitiesReportsPerEventHookStates(t *testing.T) {
	home := t.TempDir()
	caps := Capabilities(home)
	if len(caps) == 0 {
		t.Fatal("能力表不能为空")
	}
	byName := capsByName(caps)
	if got := byName["discovery:assets"]; got.State != adapter.CapabilitySupported {
		t.Fatalf("discovery:assets = %+v", got)
	}
	required := []string{
		"codex.version", "hook:runtime", "hook:install", "hook:trust", "hook:integrity",
		"hook:sync:PreToolUse", "hook:sync:PermissionRequest", "hook:sync:UserPromptSubmit",
		"hook:observe:SessionStart", "hook:observe:Interrupt",
		"hook:observe:PreModelRequest", "hook:observe:PostModelRequest",
		"hook:surface:cli", "hook:surface:exec", "hook:surface:cloud",
	}
	for _, name := range required {
		capability, ok := byName[name]
		if !ok {
			t.Fatalf("能力表缺少 %q", name)
		}
		switch capability.State {
		case adapter.CapabilitySupported, adapter.CapabilityUnsupported, adapter.CapabilityUnknown,
			adapter.CapabilityPendingReview:
		default:
			t.Fatalf("%s 使用了非法状态 %q", name, capability.State)
		}
		if capability.State != adapter.CapabilitySupported && capability.Reason == "" {
			t.Fatalf("%s 必须说明原因: %+v", name, capability)
		}
	}
	// 未安装 hooks 的 home 绝不能报告运行时已可用。
	if got := byName["hook:runtime"]; got.State == adapter.CapabilitySupported {
		t.Fatalf("未安装时 hook:runtime 不应 supported: %+v", got)
	}
	if got := byName["hook:surface:cloud"]; got.State != adapter.CapabilityUnsupported {
		t.Fatalf("hook:surface:cloud = %+v", got)
	}
}

func TestWriteIntegrationStateMirrorsRuntimeState(t *testing.T) {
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
	// 安装证据必须镜像到 Codex 配置目录，供 Capabilities(home) 读取。
	runtimeState, err := ReadRuntimeState(home)
	if err != nil {
		t.Fatalf("ReadRuntimeState: %v", err)
	}
	if runtimeState.HooksHash != "abc123" || !runtimeState.TrustRequired {
		t.Fatalf("运行状态未镜像安装证据: %+v", runtimeState)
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
