package openclaw

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func capabilityByName(t *testing.T, caps []adapter.Capability, name string) adapter.Capability {
	t.Helper()
	for _, cap := range caps {
		if cap.Name == name {
			return cap
		}
	}
	t.Fatalf("能力 %q 未上报", name)
	return adapter.Capability{}
}

func TestCapabilitiesAtBaseline(t *testing.T) {
	caps := capabilitiesForVersion(MinSupportedVersion, "")
	if got := capabilityByName(t, caps, "openclaw.version"); got.State != adapter.CapabilitySupported {
		t.Fatalf("openclaw.version = %q", got.State)
	}
	syncTool := capabilityByName(t, caps, "hook:sync:before_tool_call")
	if syncTool.State != adapter.CapabilityUnknown {
		t.Fatalf("未检测安装状态时 hook:sync:before_tool_call 应为 unknown，得到 %q", syncTool.State)
	}
	wantActions := map[string]bool{"observe": true, "block": true, "redact": true}
	if len(syncTool.Actions) != len(wantActions) {
		t.Fatalf("before_tool_call actions = %v", syncTool.Actions)
	}
	for _, action := range syncTool.Actions {
		if !wantActions[action] {
			t.Fatalf("before_tool_call 包含未知 action %q", action)
		}
	}
	for _, event := range openclawObserveEvents {
		cap := capabilityByName(t, caps, "hook:observe:"+event)
		if cap.State != adapter.CapabilityUnknown {
			t.Errorf("hook:observe:%s 在未实机观察前应为 unknown，得到 %q", event, cap.State)
		}
	}
}

func TestCapabilitiesBelowMinimumAreUnsupported(t *testing.T) {
	caps := capabilitiesForVersion("2026.9.36", "")
	if got := capabilityByName(t, caps, "openclaw.version"); got.State != adapter.CapabilityUnsupported {
		t.Fatalf("openclaw.version = %q", got.State)
	}
	for _, name := range []string{"hook:bridge", "hook:install", "hook:observe:session_start", "hook:sync:before_tool_call"} {
		if got := capabilityByName(t, caps, name); got.State != adapter.CapabilityUnsupported {
			t.Errorf("%s = %q，低于最低版本应为 unsupported", name, got.State)
		}
	}
}

func TestCapabilitiesAboveBaselineAreUnknown(t *testing.T) {
	caps := capabilitiesForVersion("2026.11.1", "")
	if got := capabilityByName(t, caps, "openclaw.version"); got.State != adapter.CapabilityUnknown {
		t.Fatalf("openclaw.version = %q", got.State)
	}
	if got := capabilityByName(t, caps, "hook:sync:before_tool_call"); got.State != adapter.CapabilityUnknown {
		t.Fatalf("高于已验证版本时同步点应为 unknown，得到 %q", got.State)
	}
	if got := capabilityByName(t, caps, "hook:sync:before_tool_call"); got.Reason == "" {
		t.Fatal("unknown 状态必须给出 reason")
	}
}

func TestCapabilitiesWithoutVersionAreUnknown(t *testing.T) {
	caps := capabilitiesForVersion("", "未安装 OpenClaw")
	got := capabilityByName(t, caps, "openclaw.version")
	if got.State != adapter.CapabilityUnknown || got.Reason != "未安装 OpenClaw" {
		t.Fatalf("openclaw.version = %+v", got)
	}
}
