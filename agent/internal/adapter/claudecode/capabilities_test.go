package claudecode

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestProbeCapabilityStateMapping(t *testing.T) {
	cases := []struct {
		in   platform.State
		want adapter.CapabilityState
	}{
		{platform.StateSupported, adapter.CapabilitySupported},
		{platform.StateUnsupported, adapter.CapabilityUnsupported},
		{platform.StatePlanned, adapter.CapabilityUnknown},
		{platform.StatePermissionDenied, adapter.CapabilityUnknown},
		{platform.State("something-else"), adapter.CapabilityUnknown},
	}
	for _, testCase := range cases {
		if got := probeCapabilityState(testCase.in); got != testCase.want {
			t.Errorf("%q => %q，期望 %q", testCase.in, got, testCase.want)
		}
	}
}

func TestCapabilitiesIncludeOSProbeEntries(t *testing.T) {
	caps := Capabilities("")
	byName := make(map[string]adapter.Capability, len(caps))
	for _, capability := range caps {
		byName[capability.Name] = capability
	}

	for _, want := range platform.CapabilitiesForOS(goruntime.GOOS) {
		got, ok := byName[want.Name]
		if !ok {
			t.Fatalf("能力列表缺少 %s", want.Name)
		}
		if got.Surface != "os-probe" {
			t.Errorf("%s: surface = %q，期望 os-probe", want.Name, got.Surface)
		}
		if got.State != probeCapabilityState(want.State) {
			t.Errorf("%s: state = %q，期望 %q", want.Name, got.State, probeCapabilityState(want.State))
		}
		if got.Reason != want.Reason {
			t.Errorf("%s: reason 未透传", want.Name)
		}
	}

	// 旧的占位能力名已由具体探针能力取代，不应继续上报。
	if _, ok := byName["os:network:enumerate"]; ok {
		t.Errorf("不应再上报 os:network:enumerate")
	}
}

func capabilityByName(caps []adapter.Capability, name string) (adapter.Capability, bool) {
	for _, capability := range caps {
		if capability.Name == name {
			return capability, true
		}
	}
	return adapter.Capability{}, false
}

func TestCapabilitiesRequireInstalledManagedHooks(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")

	before := capabilitiesFor(settings, "2.1.0", "", "cli", "")
	for _, event := range []string{"PreToolUse", "UserPromptSubmit", "FileChanged"} {
		capability, ok := capabilityByName(before, "hook:"+event)
		if !ok {
			t.Fatalf("缺少能力 hook:%s", event)
		}
		if capability.State == adapter.CapabilitySupported {
			t.Errorf("未安装时 hook:%s 不应为 supported", event)
		}
	}

	if err := Install(settings, exePath, "/etc/axivow/agent.yaml"); err != nil {
		t.Fatal(err)
	}
	after := capabilitiesFor(settings, "2.1.0", "", "cli", "")

	pre, _ := capabilityByName(after, "hook:PreToolUse")
	if pre.State != adapter.CapabilitySupported || !strings.Contains(strings.Join(pre.Actions, ","), "block") {
		t.Errorf("已安装后 PreToolUse = %#v，期望 supported + block", pre)
	}
	submit, _ := capabilityByName(after, "hook:UserPromptSubmit")
	if submit.State != adapter.CapabilitySupported || !strings.Contains(strings.Join(submit.Actions, ","), "block") {
		t.Errorf("已安装后 UserPromptSubmit = %#v，期望 supported + block", submit)
	}
	fileChanged, _ := capabilityByName(after, "hook:FileChanged")
	if fileChanged.State != adapter.CapabilityUnknown {
		t.Errorf("FileChanged 应为 unknown/observe，实际 state=%q", fileChanged.State)
	}
	if len(fileChanged.Actions) != 1 || fileChanged.Actions[0] != "observe" {
		t.Errorf("FileChanged actions = %v，期望 [observe]", fileChanged.Actions)
	}
	post, _ := capabilityByName(after, "hook:PostToolUse")
	if post.State != adapter.CapabilityUnknown {
		t.Errorf("PostToolUse 应为 unknown，实际 %q", post.State)
	}
}

func TestCapabilitiesUnsupportedWhenHooksBlocked(t *testing.T) {
	cases := []struct {
		name     string
		settings string
	}{
		{"disableAllHooks", `{"disableAllHooks":true}`},
		{"allowManagedHooksOnly", `{"allowManagedHooksOnly":true}`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			settings := filepath.Join(dir, "settings.json")
			if err := os.WriteFile(settings, []byte(testCase.settings), 0o600); err != nil {
				t.Fatal(err)
			}
			caps := capabilitiesFor(settings, "2.1.0", "", "cli", "")
			pre, ok := capabilityByName(caps, "hook:PreToolUse")
			if !ok {
				t.Fatal("缺少 hook:PreToolUse")
			}
			if pre.State != adapter.CapabilityUnsupported {
				t.Errorf("state = %q，期望 unsupported", pre.State)
			}
			if pre.Reason == "" {
				t.Error("unsupported 时应说明原因")
			}
		})
	}
}
