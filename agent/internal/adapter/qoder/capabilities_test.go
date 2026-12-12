package qoder

import (
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func findCap(t *testing.T, caps []adapter.Capability, name string) adapter.Capability {
	t.Helper()
	for _, c := range caps {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("缺少能力 %s", name)
	return adapter.Capability{}
}

func TestCapabilitiesVersionGates(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name        string
		version     string
		bypass      BypassState
		state       IntegrationState
		wantRuntime adapter.CapabilityState
		wantInstall adapter.CapabilityState
	}{
		{"unknown-version", "", BypassState{State: BypassEnabled}, IntegrationState{}, adapter.CapabilityUnknown, adapter.CapabilityUnknown},
		{"too-old", "1.0.20", BypassState{State: BypassEnabled}, IntegrationState{}, adapter.CapabilityUnsupported, adapter.CapabilityUnsupported},
		{"pending-review", "1.1.81", BypassState{State: BypassEnabled}, IntegrationState{}, adapter.CapabilityUnknown, adapter.CapabilitySupported},
		{"active", "1.1.81", BypassState{State: BypassEnabled}, IntegrationState{LastHookEventAt: &now}, adapter.CapabilitySupported, adapter.CapabilitySupported},
		{"kill-switch", "1.1.81", BypassState{State: BypassDisabledByKillSwitch, Reason: "disabled"}, IntegrationState{LastHookEventAt: &now}, adapter.CapabilityUnsupported, adapter.CapabilityUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caps := capabilitiesFor(tc.version, "", tc.bypass, "missing", tc.state, International)
			runtimeCap := findCap(t, caps, "hook:runtime")
			if runtimeCap.State != tc.wantRuntime {
				t.Fatalf("hook:runtime = %s (%s)，期望 %s", runtimeCap.State, runtimeCap.Reason, tc.wantRuntime)
			}
			installCap := findCap(t, caps, "hook:install")
			if installCap.State != tc.wantInstall {
				t.Fatalf("hook:install = %s，期望 %s", installCap.State, tc.wantInstall)
			}
		})
	}
}

func TestCapabilitiesHeadlessGate(t *testing.T) {
	caps := capabilitiesFor("1.0.40", "", BypassState{State: BypassEnabled}, "ok", IntegrationState{}, International)
	headless := findCap(t, caps, "hook:surface:headless")
	if headless.State != adapter.CapabilityUnknown {
		t.Fatalf("1.0.40 headless = %s，期望 unknown", headless.State)
	}
	sync := findCap(t, caps, "hook:sync:PreToolUse")
	if !contains(sync.Actions, "block") || !contains(sync.Actions, "observe") {
		t.Fatalf("PreToolUse 动作 = %v", sync.Actions)
	}
	observe := 0
	for _, c := range caps {
		if strings.HasPrefix(c.Name, "hook:observe:") {
			observe++
		}
	}
	if observe != 28 {
		t.Fatalf("观察事件数 = %d，期望 28（15 个已注册 + 13 个未注册）", observe)
	}
}

// TestCapabilitiesUnregisteredEventsExplicit 断言客户端已实现但 P0 未注册的
// 事件不会从能力表消失，避免用户把“未注册”误当成“已覆盖”。
func TestCapabilitiesUnregisteredEventsExplicit(t *testing.T) {
	caps := capabilitiesFor("1.1.110", "", BypassState{State: BypassEnabled}, "ok", IntegrationState{}, International)
	cases := map[string]adapter.CapabilityState{
		"hook:observe:TaskCreated":    adapter.CapabilityUnknown,
		"hook:observe:TeammateIdle":   adapter.CapabilityUnknown,
		"hook:observe:CwdChanged":     adapter.CapabilityUnknown,
		"hook:observe:ImagePrepare":   adapter.CapabilityUnknown,
		"hook:observe:WorktreeCreate": adapter.CapabilityUnsupported,
	}
	for name, want := range cases {
		capability := findCap(t, caps, name)
		if capability.State != want {
			t.Fatalf("%s = %q，期望 %q（reason=%q）", name, capability.State, want, capability.Reason)
		}
		if strings.TrimSpace(capability.Reason) == "" {
			t.Fatalf("%s 缺少未注册原因", name)
		}
	}
}

func TestCapabilitiesHeadlessSupportedFrom1047(t *testing.T) {
	caps := capabilitiesFor("1.1.81", "", BypassState{State: BypassEnabled}, "ok", IntegrationState{}, International)
	headless := findCap(t, caps, "hook:surface:headless")
	if headless.State != adapter.CapabilitySupported {
		t.Fatalf("1.1.81 headless = %s，期望 supported", headless.State)
	}
	// 国内版产品名与能力独立
	cnCaps := capabilitiesFor("1.1.81", "", BypassState{State: BypassEnabled}, "ok", IntegrationState{}, CN)
	if got := findCap(t, cnCaps, "qoder-cn.version"); got.ProductVersion != "1.1.81" {
		t.Fatalf("国内版版本能力 = %+v", got)
	}
}

// 真实客户端矩阵（2026-11-06）只证明 hook 被加载，Qoder 未登录、未完成 deny
// 对照；所有事件能力保持 pending_review，不能进入 canary/执行。
func TestCapabilitiesEventEvidenceTable(t *testing.T) {
	now := time.Now().UTC()
	caps := capabilitiesFor("1.1.81", "", BypassState{State: BypassEnabled},
		"ok", IntegrationState{LastHookEventAt: &now}, International)
	want := map[string]adapter.CapabilityState{
		"hook:sync:PreToolUse":        adapter.CapabilityPendingReview,
		"hook:sync:UserPromptSubmit":  adapter.CapabilityPendingReview,
		"hook:sync:PermissionRequest": adapter.CapabilityPendingReview,
		"hook:observe:SessionEnd":     adapter.CapabilityPendingReview,
	}
	for name, wantState := range want {
		capability := findCap(t, caps, name)
		if capability.State != wantState {
			t.Fatalf("%s = %q，期望 %q（reason=%q）", name, capability.State, wantState, capability.Reason)
		}
		if !strings.Contains(capability.Reason, "pending_review") {
			t.Fatalf("%s reason 未记录 pending_review：%q", name, capability.Reason)
		}
	}
}

func TestVersionCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.1.81", "1.0.29", true},
		{"1.0.29", "1.0.29", true},
		{"1.0.28", "1.0.29", false},
		{"1.0.47", "1.0.47", true},
		{"1.0.46", "1.0.47", false},
		{"2.0.0-beta.1", "1.9.9", true},
		{"", "1.0.0", false},
		{"nonsense", "1.0.0", false},
	}
	for _, tc := range cases {
		if got := versionAtLeast(tc.a, tc.b); got != tc.want {
			t.Fatalf("versionAtLeast(%q,%q) = %v，期望 %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
