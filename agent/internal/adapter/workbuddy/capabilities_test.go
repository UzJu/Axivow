package workbuddy

import (
	"path/filepath"
	"slices"
	"strings"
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

func TestCapabilitiesVerifiedButUninstalledIsUnknown(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	caps := Capabilities(home)
	if stateOf(caps, "hook:SubagentStop") != adapter.CapabilityUnknown {
		t.Fatal("未安装 handler 的事件必须为 unknown")
	}
	// 语义已验证但尚未安装 Axivow handler：仍为 unknown。
	if stateOf(caps, "hook:PreToolUse") != adapter.CapabilityUnknown {
		t.Fatal("verified but uninstalled event must be unknown")
	}
}

func TestCapabilitiesInstalledPreToolUseIsPendingReview(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	if err := InstallSettings(filepath.Join(home, ".workbuddy", "settings.json"), "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
		t.Fatal(err)
	}
	capability := capabilityByName(t, Capabilities(home), "hook:PreToolUse")
	if capability.State != adapter.CapabilityPendingReview {
		t.Fatalf("installed PreToolUse = %q，仅静态 schema 证据应为 pending_review", capability.State)
	}
	if capability.Reason == "" || !strings.Contains(capability.Reason, "2.191.0") {
		t.Fatalf("pending_review 必须说明真实客户端派发证据：%q", capability.Reason)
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

// 已写入 handler 的事件：CLI 2.191.0 真实回合验证过派发，保持 pending_review；
// 未注册的官方名单事件仍为 unknown。
func TestCapabilitiesInstalledVerifiedEventIsPendingReview(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	if err := InstallSettings(filepath.Join(home, ".workbuddy", "settings.json"), "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(Capabilities(home), "hook:SubagentStop"); got != adapter.CapabilityPendingReview {
		t.Fatalf("installed SubagentStop = %q，期望 pending_review", got)
	}
	if got := stateOf(Capabilities(home), "hook:TeammateIdle"); got != adapter.CapabilityUnknown {
		t.Fatalf("unregistered TeammateIdle = %q，期望 unknown", got)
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

// pending_review 仍声明预期动作，但不能被当作已验证阻断。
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
		{"PreToolUse", []string{"observe", "block"}},
		{"UserPromptSubmit", []string{"observe", "block"}},
		{"PostToolUse", []string{"observe"}},
		{"SessionStart", []string{"observe"}},
	}
	for _, tc := range cases {
		capability := capabilityByName(t, caps, "hook:"+tc.event)
		if capability.State != adapter.CapabilityPendingReview {
			t.Fatalf("hook:%s = %q，期望 pending_review", tc.event, capability.State)
		}
		if !slices.Equal(capability.Actions, tc.want) {
			t.Fatalf("hook:%s actions = %v，期望 %v", tc.event, capability.Actions, tc.want)
		}
	}
}

// hooks 被全局禁用时任何观察都不可能发生，不得声明 observe。
func TestCapabilitiesDisabledEventsHaveNoActions(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	mkdir(t, root)
	writeFile(t, filepath.Join(root, "settings.json"), `{"disableAllHooks":true}`)
	caps := Capabilities(home)
	for _, event := range ManagedEvents {
		capability := capabilityByName(t, caps, "hook:"+event)
		if capability.State != adapter.CapabilityUnsupported {
			t.Fatalf("hook:%s = %q，期望 unsupported", event, capability.State)
		}
		if capability.Actions != nil {
			t.Fatalf("hook:%s actions = %v，期望 nil", event, capability.Actions)
		}
	}
}

// 已验证但尚未安装 handler 的事件同样不得声明 observe。
func TestCapabilitiesVerifiedUninstalledEventsHaveNoActions(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{}`)
	capability := capabilityByName(t, Capabilities(home), "hook:PreToolUse")
	if capability.State != adapter.CapabilityUnknown {
		t.Fatalf("hook:PreToolUse = %q，期望 unknown", capability.State)
	}
	if capability.Actions != nil {
		t.Fatalf("hook:PreToolUse actions = %v，期望 nil", capability.Actions)
	}
}

// 15 个“仅能力表”事件必须全部出现，且始终为 unknown、无动作。
func TestCapabilitiesUnregisteredEventsAreUnknown(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	writeFile(t, filepath.Join(home, ".workbuddy", "settings.json"), `{"disableAllHooks":true}`)
	caps := Capabilities(home)
	versionCap := capabilityByName(t, caps, "workbuddy.version")
	if len(unregisteredEvents) != 15 {
		t.Fatalf("unregisteredEvents 数量 = %d，期望 15", len(unregisteredEvents))
	}
	for _, event := range unregisteredEvents {
		capability := capabilityByName(t, caps, "hook:"+event)
		if capability.State != adapter.CapabilityUnknown {
			t.Fatalf("hook:%s = %q，期望 unknown", event, capability.State)
		}
		if capability.Actions != nil {
			t.Fatalf("hook:%s actions = %v，期望 nil", event, capability.Actions)
		}
		if capability.ProductVersion != versionCap.ProductVersion || capability.Surface != versionCap.Surface {
			t.Fatalf("hook:%s 的 ProductVersion/Surface 与版本能力不一致：%q/%q vs %q/%q",
				event, capability.ProductVersion, capability.Surface, versionCap.ProductVersion, versionCap.Surface)
		}
	}
}
