package openclaw

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func gateFixture(t *testing.T, plugins map[string]any) string {
	t.Helper()
	home := t.TempDir()
	oldBinary := findOpenClawBinary
	oldRunner := runOpenClawCLI
	findOpenClawBinary = func(string) (string, string) { return "/fake/openclaw", "" }
	runOpenClawCLI = func(_ context.Context, _, _, _ string, args ...string) ([]byte, error) {
		return json.Marshal(plugins)
	}
	t.Cleanup(func() {
		findOpenClawBinary = oldBinary
		runOpenClawCLI = oldRunner
	})
	return home
}

func pluginConfig(conversationAccess bool, enabled bool) map[string]any {
	return map[string]any{
		"enabled": true,
		"allow":   []any{"axivow-security"},
		"deny":    []any{},
		"entries": map[string]any{
			"axivow-security": map[string]any{
				"enabled": enabled,
				"hooks":   map[string]any{"allowConversationAccess": conversationAccess},
			},
		},
	}
}

func TestGateStateOK(t *testing.T) {
	home := gateFixture(t, pluginConfig(true, true))
	gate := gateStateForVersion(home, "2026.10.9", "")
	if gate.State != "ok" {
		t.Fatalf("gate = %+v", gate)
	}
	if !gate.ConversationAccess || !gate.PluginAllowed || !gate.EntryEnabled {
		t.Fatalf("gate = %+v", gate)
	}
}

func TestGateStateMissingConversationAccess(t *testing.T) {
	home := gateFixture(t, pluginConfig(false, true))
	gate := gateStateForVersion(home, "2026.10.9", "")
	if gate.State != "ok" || gate.ConversationAccess {
		t.Fatalf("gate = %+v", gate)
	}
	caps := capabilitiesWithGate("2026.10.9", "", gate)
	if got := capabilityByName(t, caps, "hook:sync:before_tool_call"); got.State != adapter.CapabilitySupported {
		t.Fatalf("工具门禁不依赖会话权限，得到 %q", got.State)
	}
	if got := capabilityByName(t, caps, "hook:sync:before_agent_run"); got.State != adapter.CapabilityUnsupported {
		t.Fatalf("before_agent_run 缺少会话权限应为 unsupported，得到 %q", got.State)
	}
	if got := capabilityByName(t, caps, "hook:observe:llm_input"); got.State != adapter.CapabilityUnsupported {
		t.Fatalf("llm_input 缺少会话权限应为 unsupported，得到 %q", got.State)
	}
}

func TestGateStateDenied(t *testing.T) {
	plugins := pluginConfig(true, true)
	plugins["deny"] = []any{"axivow-security"}
	home := gateFixture(t, plugins)
	gate := gateStateForVersion(home, "2026.10.9", "")
	if gate.State != "denied" || gate.Reason == "" {
		t.Fatalf("gate = %+v", gate)
	}
	caps := capabilitiesWithGate("2026.10.9", "", gate)
	if got := capabilityByName(t, caps, "hook:sync:before_tool_call"); got.State != adapter.CapabilityUnsupported {
		t.Fatalf("deny 后同步门禁应为 unsupported，得到 %q", got.State)
	}
}

func TestGateStateNotAllowed(t *testing.T) {
	plugins := pluginConfig(true, true)
	plugins["allow"] = []any{"other"}
	home := gateFixture(t, plugins)
	gate := gateStateForVersion(home, "2026.10.9", "")
	if gate.State != "not_allowed" {
		t.Fatalf("gate = %+v", gate)
	}
}

func TestGateStateDisabled(t *testing.T) {
	plugins := pluginConfig(true, true)
	plugins["enabled"] = false
	home := gateFixture(t, plugins)
	gate := gateStateForVersion(home, "2026.10.9", "")
	if gate.State != "disabled" || gate.PluginsEnabled {
		t.Fatalf("gate = %+v", gate)
	}
}

func TestGateStateNotInstalled(t *testing.T) {
	home := gateFixture(t, map[string]any{"enabled": true, "allow": []any{"axivow-security"}, "entries": map[string]any{}})
	gate := gateStateForVersion(home, "2026.10.9", "")
	if gate.State != "not_installed" {
		t.Fatalf("gate = %+v", gate)
	}
}
