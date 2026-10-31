package workbuddy

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func stateOf(caps []adapter.Capability, name string) adapter.CapabilityState {
	for _, c := range caps {
		if c.Name == name {
			return c.State
		}
	}
	return adapter.CapabilityState("")
}

func capabilityByName(t *testing.T, caps []adapter.Capability, name string) adapter.Capability {
	t.Helper()
	for _, c := range caps {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("能力表中缺少 %s", name)
	return adapter.Capability{}
}

func TestCapabilitiesReportNotInstalled(t *testing.T) {
	home := t.TempDir()
	caps := Capabilities(home)
	if stateOf(caps, "hook:install") != adapter.CapabilityUnknown {
		t.Fatal("missing product must be unknown, not supported")
	}
}

func TestCapabilitiesReportHooksDisabled(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	mkdir(t, root)
	writeFile(t, filepath.Join(root, "settings.json"), `{"disableAllHooks":true}`)
	if stateOf(Capabilities(home), "hook:install") != adapter.CapabilityUnsupported {
		t.Fatal("disableAllHooks must report unsupported")
	}
}

func TestCapabilitiesUnverifiedEventsAreUnknown(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	caps := Capabilities(home)
	if stateOf(caps, "hook:SubagentStop") != adapter.CapabilityUnknown {
		t.Fatal("unverified event must be unknown")
	}
	// 语义已验证但尚未安装 Axivow handler：仍为 unknown。
	if stateOf(caps, "hook:PreToolUse") != adapter.CapabilityUnknown {
		t.Fatal("verified but uninstalled event must be unknown")
	}
}

func TestCapabilitiesInstalledPreToolUseIsSupported(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	if err := InstallSettings(filepath.Join(home, ".workbuddy", "settings.json"), "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
		t.Fatal(err)
	}
	if stateOf(Capabilities(home), "hook:PreToolUse") != adapter.CapabilitySupported {
		t.Fatal("installed PreToolUse must be supported")
	}
}

// 数据根存在但尚无 Axivow 条目即满足可安装条件；安装不等于已运行。
func TestCapabilitiesInstallableWithoutAxivowEntries(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	caps := Capabilities(home)
	if got := stateOf(caps, "hook:install"); got != adapter.CapabilitySupported {
		t.Fatalf("hook:install = %q，期望 supported", got)
	}
	if got := stateOf(caps, "hook:runtime"); got != adapter.CapabilityUnknown {
		t.Fatalf("hook:runtime = %q，期望 unknown", got)
	}
}

// 已写入 handler 但从未实机观察触发的事件仍为 unknown。
func TestCapabilitiesInstalledUnverifiedEventStaysUnknown(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	if err := InstallSettings(filepath.Join(home, ".workbuddy", "settings.json"), "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(Capabilities(home), "hook:SubagentStop"); got != adapter.CapabilityUnknown {
		t.Fatalf("installed but unobserved SubagentStop = %q，期望 unknown", got)
	}
}

func TestCapabilitiesDisabledHooksMarkEventsUnsupported(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	mkdir(t, root)
	writeFile(t, filepath.Join(root, "settings.json"), `{"disableAllHooks":true}`)
	caps := Capabilities(home)
	for _, event := range ManagedEvents {
		if got := stateOf(caps, "hook:"+event); got != adapter.CapabilityUnsupported {
			t.Fatalf("hook:%s = %q，期望 unsupported", event, got)
		}
	}
}

// 只有 supported 的 PreToolUse 声明 block/redact，UserPromptSubmit 声明 block。
func TestCapabilitiesActionsRespectSyncControlPoints(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	if err := InstallSettings(filepath.Join(home, ".workbuddy", "settings.json"), "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
		t.Fatal(err)
	}
	caps := Capabilities(home)
	cases := []struct {
		event string
		want  []string
	}{
		{"PreToolUse", []string{"observe", "block", "redact"}},
		{"UserPromptSubmit", []string{"observe", "block"}},
		{"PostToolUse", []string{"observe"}},
		{"SessionStart", []string{"observe"}},
	}
	for _, tc := range cases {
		capability := capabilityByName(t, caps, "hook:"+tc.event)
		if capability.State != adapter.CapabilitySupported {
			t.Fatalf("hook:%s = %q，期望 supported", tc.event, capability.State)
		}
		if !slices.Equal(capability.Actions, tc.want) {
			t.Fatalf("hook:%s actions = %v，期望 %v", tc.event, capability.Actions, tc.want)
		}
	}
}
