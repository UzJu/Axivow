package hermes

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// testExePath 与 testConfigPath 复用 hooksfile_test.go 的安装路径常量。

// capabilityHome 返回一个带（或不带）桩 hermes 二进制的临时 home，并清空 PATH
// 以保证版本探测只看到桩文件或明确失败，不依赖主机实际安装。
func capabilityHome(t *testing.T, versionOutput string) string {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("桩可执行脚本仅用于类 Unix 平台")
	}
	home := t.TempDir()
	t.Setenv("PATH", "")
	if versionOutput != "" {
		writeStubHermes(t, home, "#!/bin/sh\necho '"+versionOutput+"'\n")
	}
	return home
}

// useHomeAsUserHome 把 home 设为当前用户 home：hook 进程按它解析集成状态路径
// （R19），测试因此不会写入真实 ~/.axivow。
func useHomeAsUserHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	if goruntime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
}

func capabilitiesByName(home string) map[string]adapter.Capability {
	byName := map[string]adapter.Capability{}
	for _, capability := range Capabilities(home) {
		byName[capability.Name] = capability
	}
	return byName
}

// installManagedHooks 在 home 下写入 11 个 Axivow 自有条目。
func installManagedHooks(t *testing.T, home string) {
	installManagedHooksForVersion(t, home, "")
}

// installManagedHooksForVersion 按声明版本写入该版本支持的全部自有条目；
// 扩展事件需要非空版本才会写入。
func installManagedHooksForVersion(t *testing.T, home, version string) {
	t.Helper()
	if err := InstallHooks(ConfigPath(home), testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10, ProductVersion: version}); err != nil {
		t.Fatalf("安装测试 Hook: %v", err)
	}
}

// approveManagedEvents 只读地模拟用户在 Hermes 中逐项确认指定事件。
func approveManagedEvents(t *testing.T, home string, events []string) {
	t.Helper()
	approvals := make([]consentApproval, 0, len(events))
	for _, event := range events {
		approvals = append(approvals, consentApproval{
			Event:   event,
			Command: ManagedCommand(event, testExePath, testConfigPath),
		})
	}
	data, err := json.Marshal(consentAllowlist{Approvals: approvals})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(AllowlistPath(home)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(AllowlistPath(home), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// activateRuntime 构造“已安装、已确认、已收到首个事件”的完整状态。
func activateRuntime(t *testing.T, home string) {
	activateRuntimeForVersion(t, home, "")
}

// activateRuntimeForVersion 按声明版本安装该版本支持的全部事件，再构造
// consent、安装指纹与首个事件状态。
func activateRuntimeForVersion(t *testing.T, home, version string) {
	t.Helper()
	installManagedHooksForVersion(t, home, version)
	approveManagedEvents(t, home, ManagedEvents())
	if err := WriteIntegrationState(DefaultStatePath(home), home); err != nil {
		t.Fatal(err)
	}
	if err := RefreshLastHookEvent(DefaultStatePath(home), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}

// assertAllReasons 断言每条能力都带非空原因，避免粗粒度映射丢证据。
func assertAllReasons(t *testing.T, caps []adapter.Capability) {
	t.Helper()
	for _, capability := range caps {
		if strings.TrimSpace(capability.Reason) == "" {
			t.Fatalf("能力 %s(%s) 缺少原因", capability.Name, capability.State)
		}
	}
}

func TestVersionComparison(t *testing.T) {
	cases := []struct {
		version string
		want    bool
	}{
		{"0.20.4", false},
		{"0.20.5", true},
		{"0.20.6", true},
		{"0.21.0", true},
		{"0.22.5", true}, // 测试 VM 上的 Hermes 版本
		{"0.30.0", true},
		{"1.0.0", true},
		{"0.20.5-rc1", false}, // 预发布低于同号正式版本
		{"0.20", false},
		{"", false},
		{"garbage", false},
	}
	for _, tc := range cases {
		if got := versionSupported(tc.version); got != tc.want {
			t.Errorf("versionSupported(%q) = %v，期望 %v", tc.version, got, tc.want)
		}
	}
}

func TestCapabilitiesVersionGate(t *testing.T) {
	cases := []struct {
		name       string
		output     string
		wantState  adapter.CapabilityState
		wantReason string
	}{
		{"低于最低版本", "Hermes Agent v0.20.4 (2026.8.1) · build 1", adapter.CapabilityUnsupported, underMinVersionReason},
		{"最低版本", "Hermes Agent v0.20.5 (2026.8.19) · build 2", adapter.CapabilitySupported, installSupportedReason},
		{"次版本号更高", "Hermes Agent v0.21.0 (2026.9.1) · build 3", adapter.CapabilitySupported, installSupportedReason},
		{"主版本号更高", "Hermes Agent v1.0.0 (2027.1.1) · build 4", adapter.CapabilitySupported, installSupportedReason},
		{"远高于最低版本", "Hermes Agent v0.30.0 (2027.6.1) · build 5", adapter.CapabilitySupported, installSupportedReason},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := capabilityHome(t, tc.output)
			byName := capabilitiesByName(home)
			install := byName["hook:install"]
			if install.State != tc.wantState {
				t.Fatalf("hook:install = %+v，期望 %s", install, tc.wantState)
			}
			if install.Reason != tc.wantReason {
				t.Fatalf("hook:install reason = %q，期望 %q", install.Reason, tc.wantReason)
			}
			// 版本维度不得出现 unknown：高于最低版本一律 supported。
			if install.State == adapter.CapabilityUnknown {
				t.Fatal("版本维度不应出现 unknown")
			}
			// 未安装时 runtime 报告 unsupported，但原因是“未安装”，不是版本。
			runtimeCap := byName["hook:runtime"]
			if runtimeCap.State == adapter.CapabilityUnknown {
				t.Fatal("版本维度不应让 hook:runtime 变成 unknown")
			}
			switch tc.wantState {
			case adapter.CapabilityUnsupported:
				if runtimeCap.Reason != underMinVersionReason {
					t.Fatalf("低于最低版本时 hook:runtime reason = %q", runtimeCap.Reason)
				}
			default:
				if runtimeCap.Reason != notInstalledReason {
					t.Fatalf("版本支持但未安装时 hook:runtime reason = %q", runtimeCap.Reason)
				}
			}
		})
	}
}

func TestCapabilitiesVersionUnreadable(t *testing.T) {
	// 无法探测版本时 Capabilities 传入 version=""；用纯映射验证固定原因，
	// 避免依赖主机上是否恰好安装了 Hermes。
	caps := buildCapabilities(capabilityFacts{versionReason: "未在 PATH 或用户目录中发现 Hermes CLI"})
	byName := map[string]adapter.Capability{}
	for _, capability := range caps {
		byName[capability.Name] = capability
	}
	for _, name := range []string{"hook:install", "hook:runtime"} {
		got := byName[name]
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("%s = %+v，期望 unsupported", name, got)
		}
		if got.Reason != versionUnreadableReason {
			t.Fatalf("%s reason = %q，期望 %q", name, got.Reason, versionUnreadableReason)
		}
	}
	if got := byName["hermes.version"].State; got == adapter.CapabilityUnknown {
		t.Fatalf("版本读取失败不应标 unknown：%s", got)
	}
	assertAllReasons(t, caps)
}

func TestCapabilitiesConsentStates(t *testing.T) {
	allEvents := ManagedEvents()
	cases := []struct {
		name       string
		setup      func(t *testing.T, home string)
		expectFact ConsentStatus
		wantState  adapter.CapabilityState
		wantReason string
	}{
		{
			name: "全量确认",
			setup: func(t *testing.T, home string) {
				installManagedHooks(t, home)
				approveManagedEvents(t, home, allEvents)
			},
			expectFact: ConsentTrusted,
			wantState:  adapter.CapabilitySupported,
			wantReason: "trusted",
		},
		{
			name: "自动接受",
			setup: func(t *testing.T, home string) {
				if err := os.MkdirAll(HermesHome(home), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(ConfigPath(home), []byte("hooks_auto_accept: true\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			expectFact: ConsentAutoAccept,
			wantState:  adapter.CapabilitySupported,
			wantReason: "auto_accept",
		},
		{
			name: "部分确认",
			setup: func(t *testing.T, home string) {
				installManagedHooks(t, home)
				approveManagedEvents(t, home, allEvents[:1])
			},
			expectFact: ConsentPartial,
			wantState:  adapter.CapabilityUnsupported,
			wantReason: "partial",
		},
		{
			name: "未确认",
			setup: func(t *testing.T, home string) {
				installManagedHooks(t, home)
			},
			expectFact: ConsentUntrusted,
			wantState:  adapter.CapabilityUnsupported,
			wantReason: "untrusted",
		},
		{
			name: "无法读取",
			setup: func(t *testing.T, home string) {
				if err := os.MkdirAll(HermesHome(home), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(ConfigPath(home), []byte("hooks: [\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			expectFact: ConsentUnknown,
			wantState:  adapter.CapabilityUnknown,
			wantReason: "无法读取",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
			tc.setup(t, home)
			if got := ReadConsent(home); got != tc.expectFact {
				t.Fatalf("ReadConsent = %q，期望 %q", got, tc.expectFact)
			}
			got := capabilitiesByName(home)["hook:consent"]
			if got.State != tc.wantState {
				t.Fatalf("hook:consent = %+v，期望 %s", got, tc.wantState)
			}
			if !strings.Contains(got.Reason, tc.wantReason) {
				t.Fatalf("hook:consent reason = %q，应包含 %q", got.Reason, tc.wantReason)
			}
		})
	}
}

func TestCapabilitiesIntegrityStates(t *testing.T) {
	cases := []struct {
		name              string
		setup             func(t *testing.T, home string)
		wantState         adapter.CapabilityState
		wantReason        string
		wantRuntimeState  adapter.CapabilityState
		wantRuntimeReason string
	}{
		{
			name:       "未安装",
			setup:      func(t *testing.T, home string) {},
			wantState:  adapter.CapabilityUnsupported,
			wantReason: integrityMissingReason,
		},
		{
			name: "没有已记录指纹",
			setup: func(t *testing.T, home string) {
				installManagedHooks(t, home)
			},
			wantState:  adapter.CapabilityUnsupported,
			wantReason: integrityForeignReason,
		},
		{
			name: "指纹一致",
			setup: func(t *testing.T, home string) {
				installManagedHooks(t, home)
				if err := WriteIntegrationState(DefaultStatePath(home), home); err != nil {
					t.Fatal(err)
				}
			},
			wantState:  adapter.CapabilitySupported,
			wantReason: integrityOKReason,
		},
		{
			name: "条目被修改",
			setup: func(t *testing.T, home string) {
				installManagedHooks(t, home)
				if err := WriteIntegrationState(DefaultStatePath(home), home); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(ConfigPath(home))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(ConfigPath(home), []byte(strings.Replace(string(data), "timeout: 10", "timeout: 11", 1)), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantState:  adapter.CapabilityUnsupported,
			wantReason: integrityModifiedReason,
		},
		{
			name: "配置不可读",
			setup: func(t *testing.T, home string) {
				if err := os.MkdirAll(HermesHome(home), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(ConfigPath(home), []byte("hooks: [\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantState:         adapter.CapabilityUnknown,
			wantReason:        integrityUnreadable,
			wantRuntimeState:  adapter.CapabilityUnknown,
			wantRuntimeReason: integrityUnreadable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
			tc.setup(t, home)
			byName := capabilitiesByName(home)
			got := byName["hook:integrity"]
			if got.State != tc.wantState {
				t.Fatalf("hook:integrity = %+v，期望 %s", got, tc.wantState)
			}
			if got.Reason != tc.wantReason {
				t.Fatalf("hook:integrity reason = %q，期望 %q", got.Reason, tc.wantReason)
			}
			if tc.wantRuntimeReason != "" {
				runtimeCap := byName["hook:runtime"]
				wantRuntimeState := tc.wantRuntimeState
				if wantRuntimeState == "" {
					wantRuntimeState = adapter.CapabilityUnsupported
				}
				if runtimeCap.State != wantRuntimeState || runtimeCap.Reason != tc.wantRuntimeReason {
					t.Fatalf("hook:runtime = %+v，期望 %s / %q", runtimeCap, wantRuntimeState, tc.wantRuntimeReason)
				}
			}
		})
	}
}

func TestCapabilitiesRuntimePendingReviewBeforeConsent(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	installManagedHooks(t, home)

	byName := capabilitiesByName(home)
	runtimeCap := byName["hook:runtime"]
	if runtimeCap.State != adapter.CapabilityUnknown {
		t.Fatalf("未完成 consent 时 hook:runtime = %+v，期望 unknown（细粒度 pending_review）", runtimeCap)
	}
	if !strings.Contains(runtimeCap.Reason, runtimePendingReview) {
		t.Fatalf("pending_review 必须写入 reason：%q", runtimeCap.Reason)
	}
	syncCap := byName["hook:sync:pre_tool_call"]
	if syncCap.State != adapter.CapabilityUnknown {
		t.Fatalf("hook:sync:pre_tool_call = %+v，期望 unknown", syncCap)
	}
	if len(syncCap.Actions) != 1 || syncCap.Actions[0] != "observe" {
		t.Fatalf("consent 未完成时只应声明 observe：%v", syncCap.Actions)
	}
}

func TestCapabilitiesRuntimeTransition(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	useHomeAsUserHome(t, home)
	installManagedHooks(t, home)
	approveManagedEvents(t, home, ManagedEvents())
	if err := WriteIntegrationState(DefaultStatePath(home), home); err != nil {
		t.Fatal(err)
	}

	byName := capabilitiesByName(home)
	runtimeCap := byName["hook:runtime"]
	if runtimeCap.State != adapter.CapabilityUnknown || !strings.Contains(runtimeCap.Reason, runtimePendingRestart) {
		t.Fatalf("收到首个事件前 hook:runtime = %+v，期望 unknown + pending_restart", runtimeCap)
	}
	if got := byName["hook:integrity"]; got.State != adapter.CapabilitySupported || got.Reason != integrityOKReason {
		t.Fatalf("安装后 hook:integrity = %+v，期望 supported / %q", got, integrityOKReason)
	}

	input, err := os.ReadFile(filepath.Join("testdata", "hooks", "pre_tool_call.json"))
	if err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(home, ".axivow", "events.jsonl")
	if err := HandleHook(strings.NewReader(string(input)), io.Discard, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}

	state, err := ReadIntegrationState(DefaultStatePath(home))
	if err != nil {
		t.Fatalf("读取状态: %v", err)
	}
	if state.LastHookEventAt == nil {
		t.Fatal("成功写入 spool 后应记录 last_hook_event_at")
	}

	byName = capabilitiesByName(home)
	if got := byName["hook:runtime"].State; got != adapter.CapabilitySupported {
		t.Fatalf("收到首个事件后 hook:runtime = %s，期望 supported", got)
	}
	syncCap := byName["hook:sync:pre_tool_call"]
	if syncCap.State != adapter.CapabilityPendingReview {
		t.Fatalf("hook:sync:pre_tool_call = %+v，期望 pending_review（未完成真实 deny 对照）", syncCap)
	}
	for _, want := range []string{"observe", "block"} {
		if !containsAction(syncCap.Actions, want) {
			t.Fatalf("同步控制点缺少动作 %q：%v", want, syncCap.Actions)
		}
	}
}

func TestCapabilitiesSyncRequiresIntegrity(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	installManagedHooks(t, home)
	approveManagedEvents(t, home, ManagedEvents())
	// 只记录事件时间，不记录命令指纹：完整性为 foreign，不得声明 block。
	if err := RefreshLastHookEvent(DefaultStatePath(home), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	byName := capabilitiesByName(home)
	if got := byName["hook:runtime"].State; got != adapter.CapabilitySupported {
		t.Fatalf("已收到事件时 hook:runtime = %s，期望 supported", got)
	}
	if got := byName["hook:integrity"]; got.State != adapter.CapabilityUnsupported || got.Reason != integrityForeignReason {
		t.Fatalf("hook:integrity = %+v，期望 unsupported / %q", got, integrityForeignReason)
	}
	syncCap := byName["hook:sync:pre_tool_call"]
	if syncCap.State != adapter.CapabilityUnknown {
		t.Fatalf("完整性未确认时 hook:sync:pre_tool_call = %+v，期望 unknown", syncCap)
	}
	for _, action := range syncCap.Actions {
		if action == "block" {
			t.Fatalf("完整性未确认时不得声明 %q：%+v", action, syncCap)
		}
	}
}

func TestCapabilitiesObserveEvents(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	events := ManagedEvents()
	if len(events) != 50 {
		t.Fatalf("事件数量 = %d，期望 50", len(events))
	}
	activateRuntime(t, home)
	byName := capabilitiesByName(home)
	for _, event := range events {
		name := "hook:observe:" + event
		capability, ok := byName[name]
		if !ok {
			t.Fatalf("缺少 %s", name)
		}
		if !supportsShellEvent(event, "0.20.5") {
			if capability.State != adapter.CapabilityUnsupported || len(capability.Actions) != 0 {
				t.Fatalf("旧版 Hermes 不应声明 %s 的能力：%+v", event, capability)
			}
			continue
		}
		if capability.State != adapter.CapabilitySupported {
			t.Fatalf("%s = %+v，期望 supported", name, capability)
		}
		if len(capability.Actions) != 1 || capability.Actions[0] != "observe" {
			t.Fatalf("%s actions = %v，期望仅 observe", name, capability.Actions)
		}
		if capability.Reason == "" {
			t.Fatalf("%s 必须说明原因", name)
		}
	}
	// 只有 pre_tool_call 有同步控制点。
	for name := range byName {
		if strings.HasPrefix(name, "hook:sync:") && name != "hook:sync:pre_tool_call" {
			t.Fatalf("不应声明其他同步控制点：%s", name)
		}
	}
}

func TestCapabilitiesObserveNotClaimedBeforeRuntime(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	installManagedHooks(t, home)
	capability := capabilitiesByName(home)["hook:observe:post_tool_call"]
	if capability.State == adapter.CapabilitySupported {
		t.Fatalf("consent 未完成时不得宣称观察已生效：%+v", capability)
	}
	if capability.Reason == "" {
		t.Fatal("未生效的观察能力必须说明原因")
	}
}

func TestCapabilitiesHooksDisabled(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	activateRuntime(t, home)

	caps := CapabilitiesWithOptions(home, CapabilityOptions{HooksEnabled: false})
	byName := map[string]adapter.Capability{}
	for _, capability := range caps {
		byName[capability.Name] = capability
	}
	if got := byName["hook:runtime"]; got.State != adapter.CapabilityUnsupported || got.Reason != hooksDisabledReason {
		t.Fatalf("enabled=false 时 hook:runtime = %+v，期望 unsupported / %q", got, hooksDisabledReason)
	}
	syncCap := byName["hook:sync:pre_tool_call"]
	for _, action := range syncCap.Actions {
		if action == "block" {
			t.Fatalf("enabled=false 时不得声明 %q：%+v", action, syncCap)
		}
	}
	if got := byName["hook:observe:pre_tool_call"]; got.State == adapter.CapabilitySupported {
		t.Fatalf("enabled=false 时不得宣称观察已生效：%+v", got)
	}
	assertAllReasons(t, caps)
}

func TestCapabilitiesStateUnreadable(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	installManagedHooks(t, home)
	approveManagedEvents(t, home, ManagedEvents())
	if err := WriteIntegrationState(DefaultStatePath(home), home); err != nil {
		t.Fatal(err)
	}
	// 状态损坏：不能当作“还没有首个事件”，只能报告未知。
	if err := os.WriteFile(DefaultStatePath(home), []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	runtimeCap := capabilitiesByName(home)["hook:runtime"]
	if runtimeCap.State != adapter.CapabilityUnknown {
		t.Fatalf("状态损坏时 hook:runtime = %+v，期望 unknown", runtimeCap)
	}
	if runtimeCap.Reason != stateUnreadableReason {
		t.Fatalf("状态损坏时 reason = %q，期望 %q", runtimeCap.Reason, stateUnreadableReason)
	}
	if strings.Contains(runtimeCap.Reason, runtimePendingRestart) {
		t.Fatalf("状态损坏不得伪造 pending_restart：%q", runtimeCap.Reason)
	}
}

// denyVerifiedVersion 在真实客户端完成了 pre_tool_call sentinel deny 对照：
// 只有在完整运行时状态成立时同步控制点才 supported；相邻版本保持 pending_review。
func TestCapabilitiesSyncDenyVerifiedVersion(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.23.6 (2026.12.6) · build 1")
	useHomeAsUserHome(t, home)
	activateRuntime(t, home)

	syncCap := capabilitiesByName(home)["hook:sync:pre_tool_call"]
	if syncCap.State != adapter.CapabilitySupported || !strings.Contains(syncCap.Reason, "deny_verified") {
		t.Fatalf("0.23.6 hook:sync:pre_tool_call = %+v，期望 supported + deny_verified", syncCap)
	}
	if !containsAction(syncCap.Actions, "block") {
		t.Fatalf("0.23.6 同步控制点缺少 block：%v", syncCap.Actions)
	}

	neighborHome := capabilityHome(t, "Hermes Agent v0.23.7 · build 1")
	useHomeAsUserHome(t, neighborHome)
	activateRuntime(t, neighborHome)
	neighbor := capabilitiesByName(neighborHome)["hook:sync:pre_tool_call"]
	if neighbor.State != adapter.CapabilityPendingReview {
		t.Fatalf("0.23.7 hook:sync:pre_tool_call = %+v，不得沿用 deny_verified", neighbor)
	}
}

// 0.23.6 的 shell registry 新增 4 个生命周期事件；只有达到各自最低版本的
// 安装才应声明 observe，旧版本保持 unsupported 且不写入配置。
func TestCapabilitiesNewLifecycleEventsVersionGate(t *testing.T) {
	newEvents := []string{"on_session_open", "on_session_prompt", "on_session_prompt_settled", "post_curator_run"}

	home := capabilityHome(t, "Hermes Agent v0.23.6 (2026.12.6) · build 1")
	useHomeAsUserHome(t, home)
	activateRuntimeForVersion(t, home, "0.23.6")
	byName := capabilitiesByName(home)
	for _, event := range newEvents {
		capability := byName["hook:observe:"+event]
		if capability.State != adapter.CapabilitySupported || len(capability.Actions) != 1 || capability.Actions[0] != "observe" {
			t.Fatalf("0.23.6 %s = %+v，期望 observe supported", event, capability)
		}
	}

	oldHome := capabilityHome(t, "Hermes Agent v0.22.5 · build 1")
	useHomeAsUserHome(t, oldHome)
	activateRuntime(t, oldHome)
	oldCaps := capabilitiesByName(oldHome)
	for _, event := range newEvents {
		capability := oldCaps["hook:observe:"+event]
		if capability.State != adapter.CapabilityUnsupported || len(capability.Actions) != 0 {
			t.Fatalf("0.22.5 %s = %+v，期望 unsupported", event, capability)
		}
		if !strings.Contains(capability.Reason, "0.23.6") {
			t.Fatalf("0.22.5 %s reason = %q，应说明最低版本 0.23.6", event, capability.Reason)
		}
	}
}

func TestCapabilitiesSurfaces(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	byName := capabilitiesByName(home)

	for _, name := range []string{"hook:surface:cli", "hook:surface:gateway"} {
		if got := byName[name].State; got != adapter.CapabilitySupported {
			t.Fatalf("%s = %s，期望 supported", name, got)
		}
	}
	for _, name := range []string{"hook:surface:desktop", "hook:surface:acp"} {
		got := byName[name]
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("%s = %+v，期望 unsupported", name, got)
		}
		if got.Reason != desktopSurfaceReason {
			t.Fatalf("%s reason = %q，期望 %q", name, got.Reason, desktopSurfaceReason)
		}
	}
}

func containsAction(actions []string, want string) bool {
	for _, action := range actions {
		if action == want {
			return true
		}
	}
	return false
}
