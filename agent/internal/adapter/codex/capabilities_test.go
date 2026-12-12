package codex

import (
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	testExePath      = "/opt/axivow/axivow-agent"
	testAxivowConfig = "/etc/axivow/agent.yaml"
)

func enabledPolicy() hookPolicyState { return hookPolicyState{Known: true} }

func disabledPolicy() hookPolicyState {
	return hookPolicyState{Known: true, Disabled: true, Reason: "hooks 被禁用：config.toml 的 [features].hooks=false"}
}

func capsByName(caps []adapter.Capability) map[string]adapter.Capability {
	byName := make(map[string]adapter.Capability, len(caps))
	for _, capability := range caps {
		byName[capability.Name] = capability
	}
	return byName
}

func mustCapability(t *testing.T, caps map[string]adapter.Capability, name string) adapter.Capability {
	t.Helper()
	capability, ok := caps[name]
	if !ok {
		t.Fatalf("能力表缺少 %q", name)
	}
	return capability
}

// trustedConfigBody 生成 config.toml [hooks.state] 条目。trusted 表示写入的
// 事件数；disabledAt 为 -1 时表示全部 enabled=true。索引固定按 0:0 生成。
func trustedConfigBody(home string, trusted, disabledAt int) string {
	return trustedConfigBodyWithPositions(home, trusted, disabledAt, nil)
}

// trustedConfigBodyWithPositions 使用调用方给出的真实 <group>:<handler> 索引；
// 未列出的官方事件按 0:0 生成。
func trustedConfigBodyWithPositions(home string, trusted, disabledAt int, positions map[string]string) string {
	var b strings.Builder
	for i, event := range managedEvents {
		if i >= trusted {
			break
		}
		position := "0:0"
		if actual, ok := positions[event]; ok {
			position = actual
		}
		key := HooksPath(home) + ":" + eventStateKey(event) + ":" + position
		key = strings.ReplaceAll(key, `\`, `\\`)
		b.WriteString("[hooks.state.\"" + key + "\"]\n")
		b.WriteString("trusted_hash = \"codex-trust-" + strconv.Itoa(i) + "\"\n")
		if i == disabledAt {
			b.WriteString("enabled = false\n")
		} else {
			b.WriteString("enabled = true\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// setupInstalledCodex 模拟一次完整安装：写入 hooks.json、记录安装指纹，并在
// config.toml 中把所有安装事件标记为 trusted。
func setupInstalledCodex(t *testing.T, home string) {
	t.Helper()
	if err := InstallHooks(HooksPath(home), testExePath, testAxivowConfig, HookTimeouts{}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	hash := ExpectedHooksHash(testExePath, testAxivowConfig, HookTimeouts{})
	productPath := filepath.Join(t.TempDir(), "codex-integration.json")
	if err := WriteIntegrationState(productPath, NewIntegrationState(home, hash)); err != nil {
		t.Fatalf("WriteIntegrationState: %v", err)
	}
	writeCodexConfig(t, home, trustedConfigBody(home, len(managedEvents), -1))
}

func assertReason(t *testing.T, capability adapter.Capability, want string) {
	t.Helper()
	if !strings.Contains(capability.Reason, want) {
		t.Fatalf("%s reason = %q，期望包含 %q", capability.Name, capability.Reason, want)
	}
}

// requireRuntimeNotSupported 断言信任不满足时 hook:runtime 不会宣称可用。
func requireRuntimeNotSupported(t *testing.T, caps map[string]adapter.Capability) {
	t.Helper()
	got := mustCapability(t, caps, "hook:runtime")
	if got.State == adapter.CapabilitySupported {
		t.Fatalf("hook:runtime 不应 supported: %+v", got)
	}
	if got.Reason == "" {
		t.Fatal("hook:runtime 应说明阻塞原因")
	}
}

// fakeCodexBinary 在 PATH 前置一个返回指定版本的 codex 可执行文件，用于走
// 完整的 DetectVersion → Capabilities 链路。
func fakeCodexBinary(t *testing.T, version string) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("fake codex 依赖 POSIX shell")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"codex-cli " + version + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCapabilitiesFullChainReportsSurfaces(t *testing.T) {
	cases := []struct {
		version  string
		wantExec adapter.CapabilityState
	}{
		{"0.124.0", adapter.CapabilityUnknown},
		{"0.141.0", adapter.CapabilitySupported},
	}
	for _, tc := range cases {
		t.Run(tc.version, func(t *testing.T) {
			fakeCodexBinary(t, tc.version)
			caps := capsByName(Capabilities(t.TempDir()))
			version := mustCapability(t, caps, "codex.version")
			if version.State != adapter.CapabilitySupported || version.ProductVersion != tc.version {
				t.Fatalf("codex.version = %+v，期望 supported/%s", version, tc.version)
			}
			cli := mustCapability(t, caps, "hook:surface:cli")
			if cli.State != adapter.CapabilitySupported || cli.Surface != capabilitySurfaceCLI {
				t.Fatalf("hook:surface:cli = %+v，期望 supported/cli", cli)
			}
			exec := mustCapability(t, caps, "hook:surface:exec")
			if exec.State != tc.wantExec || exec.Surface != capabilitySurfaceExec {
				t.Fatalf("hook:surface:exec = %+v，期望 %s/exec", exec, tc.wantExec)
			}
		})
	}
}

func TestCapabilitiesSurfaceExecVersionBoundaries(t *testing.T) {
	cases := map[string]adapter.CapabilityState{
		"0.123.0": adapter.CapabilityUnsupported,
		"0.124.0": adapter.CapabilityUnknown,
		"0.140.0": adapter.CapabilityUnknown,
		"0.141.0": adapter.CapabilitySupported,
		"":        adapter.CapabilityUnknown,
	}
	for version, want := range cases {
		caps := capsByName(capabilitiesFor(t.TempDir(), version, "", enabledPolicy()))
		exec := mustCapability(t, caps, "hook:surface:exec")
		if exec.State != want {
			t.Fatalf("版本 %q 的 hook:surface:exec = %+v，期望 %s", version, exec, want)
		}
		cli := mustCapability(t, caps, "hook:surface:cli")
		wantCLI := adapter.CapabilitySupported
		switch {
		case version == "":
			wantCLI = adapter.CapabilityUnknown
		case !SupportsHooks(version):
			wantCLI = adapter.CapabilityUnsupported
		}
		if cli.State != wantCLI {
			t.Fatalf("版本 %q 的 hook:surface:cli = %+v，期望 %s", version, cli, wantCLI)
		}
		if version == "0.140.0" {
			assertReason(t, exec, "0.141.0")
		}
	}
	if capsByName(capabilitiesFor(t.TempDir(), "0.140.0", "", enabledPolicy()))["hook:surface:exec"].State ==
		capsByName(capabilitiesFor(t.TempDir(), "0.141.0", "", enabledPolicy()))["hook:surface:exec"].State {
		t.Fatal("0.140.0 与 0.141.0 的 hook:surface:exec 状态必须不同")
	}
}

func TestCapabilitiesVersionGating(t *testing.T) {
	cases := []struct {
		name          string
		version       string
		versionReason string
		wantInstall   adapter.CapabilityState
		wantRuntime   adapter.CapabilityState
	}{
		{"0.123.0", "0.123.0", "", adapter.CapabilityUnsupported, adapter.CapabilityUnsupported},
		{"0.124.0", "0.124.0", "", adapter.CapabilitySupported, adapter.CapabilityUnknown},
		{"0.140.0", "0.140.0", "", adapter.CapabilitySupported, adapter.CapabilityUnknown},
		{"0.141.0", "0.141.0", "", adapter.CapabilitySupported, adapter.CapabilityUnknown},
		{"无法探测", "", "未在 PATH 或用户目录中发现 Codex CLI", adapter.CapabilityUnknown, adapter.CapabilityUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caps := capsByName(capabilitiesFor(t.TempDir(), tc.version, tc.versionReason, enabledPolicy()))
			install := mustCapability(t, caps, "hook:install")
			if install.State != tc.wantInstall {
				t.Fatalf("hook:install = %+v，期望 %s", install, tc.wantInstall)
			}
			runtimeCapability := mustCapability(t, caps, "hook:runtime")
			if runtimeCapability.State != tc.wantRuntime {
				t.Fatalf("hook:runtime = %+v，期望 %s", runtimeCapability, tc.wantRuntime)
			}
			if tc.wantInstall != adapter.CapabilitySupported {
				if tc.version == "" {
					assertReason(t, install, "无法探测")
				} else {
					assertReason(t, install, "0.124.0")
				}
			}
			if tc.version == "" {
				if mustCapability(t, caps, "codex.version").State != adapter.CapabilityUnknown {
					t.Fatal("无法探测版本时 codex.version 应为 unknown")
				}
			}
		})
	}
}

func TestCapabilitiesGeneratedFromInstallEvidence(t *testing.T) {
	home := t.TempDir()
	setupInstalledCodex(t, home)
	caps := capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy()))

	if got := mustCapability(t, caps, "hook:install"); got.State != adapter.CapabilitySupported {
		t.Fatalf("hook:install = %+v，期望 supported", got)
	}
	integrity := mustCapability(t, caps, "hook:integrity")
	if integrity.State != adapter.CapabilitySupported {
		t.Fatalf("hook:integrity = %+v，期望 supported", integrity)
	}
	trust := mustCapability(t, caps, "hook:trust")
	if trust.State != adapter.CapabilitySupported {
		t.Fatalf("hook:trust = %+v，期望 supported", trust)
	}
	runtimeCapability := mustCapability(t, caps, "hook:runtime")
	if runtimeCapability.State != adapter.CapabilityUnknown {
		t.Fatalf("首事件前 hook:runtime = %+v，期望 unknown", runtimeCapability)
	}
	assertReason(t, runtimeCapability, "pending_review")
	if integrity.ProductVersion != "0.141.0" || integrity.Surface != capabilitySurfaceCLI {
		t.Fatalf("hook:integrity 缺少版本/表面: %+v", integrity)
	}
}

func TestRuntimeCapabilityAfterFirstHookEvent(t *testing.T) {
	home := t.TempDir()
	setupInstalledCodex(t, home)
	state, err := ReadRuntimeState(home)
	if err != nil {
		t.Fatalf("ReadRuntimeState: %v", err)
	}
	now := time.Now().UTC()
	state.LastHookEventAt = &now
	if err := WriteRuntimeState(home, state); err != nil {
		t.Fatalf("WriteRuntimeState: %v", err)
	}
	caps := capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy()))
	if got := mustCapability(t, caps, "hook:runtime"); got.State != adapter.CapabilitySupported {
		t.Fatalf("首事件后 hook:runtime = %+v，期望 supported", got)
	}
}

func TestCapabilitiesCorruptRuntimeStateReason(t *testing.T) {
	home := t.TempDir()
	setupInstalledCodex(t, home)
	if err := os.WriteFile(RuntimeStatePath(home), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	caps := capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy()))
	runtimeCapability := mustCapability(t, caps, "hook:runtime")
	if runtimeCapability.State == adapter.CapabilitySupported {
		t.Fatalf("运行状态损坏时 hook:runtime 不应 supported: %+v", runtimeCapability)
	}
	assertReason(t, runtimeCapability, "runtime_state_unreadable")
}

func TestCapabilitiesIntegrityStates(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		home := t.TempDir()
		setupInstalledCodex(t, home)
		if got := mustCapability(t, capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy())), "hook:integrity"); got.State != adapter.CapabilitySupported {
			t.Fatalf("hook:integrity = %+v，期望 supported", got)
		}
	})
	t.Run("missing", func(t *testing.T) {
		home := t.TempDir()
		setupInstalledCodex(t, home)
		if err := os.Remove(HooksPath(home)); err != nil {
			t.Fatal(err)
		}
		got := mustCapability(t, capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy())), "hook:integrity")
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("hook:integrity = %+v，期望 unsupported", got)
		}
		assertReason(t, got, "missing")
	})
	t.Run("modified", func(t *testing.T) {
		home := t.TempDir()
		setupInstalledCodex(t, home)
		data, err := os.ReadFile(HooksPath(home))
		if err != nil {
			t.Fatal(err)
		}
		tampered := strings.Replace(string(data), "--managed-by axivow", "--managed-by axivow --tampered", 1)
		if tampered == string(data) {
			t.Fatal("测试夹具未包含自有命令")
		}
		if err := os.WriteFile(HooksPath(home), []byte(tampered), 0o600); err != nil {
			t.Fatal(err)
		}
		got := mustCapability(t, capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy())), "hook:integrity")
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("hook:integrity = %+v，期望 unsupported", got)
		}
		assertReason(t, got, "modified")
	})
	t.Run("foreign", func(t *testing.T) {
		home := t.TempDir()
		setupInstalledCodex(t, home)
		body := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo user","commandWindows":"echo user","timeout":1}]}]}}`
		if err := os.WriteFile(HooksPath(home), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		got := mustCapability(t, capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy())), "hook:integrity")
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("hook:integrity = %+v，期望 unsupported", got)
		}
		assertReason(t, got, "foreign")
	})
	t.Run("corrupt", func(t *testing.T) {
		home := t.TempDir()
		setupInstalledCodex(t, home)
		if err := os.WriteFile(HooksPath(home), []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		caps := capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy()))
		got := mustCapability(t, caps, "hook:integrity")
		if got.State != adapter.CapabilityUnknown {
			t.Fatalf("hook:integrity = %+v，期望 unknown", got)
		}
		if got.Reason == "" {
			t.Fatal("损坏的 hooks.json 必须报告原因")
		}
		if runtimeCapability := mustCapability(t, caps, "hook:runtime"); runtimeCapability.State == adapter.CapabilitySupported {
			t.Fatal("hooks.json 损坏时不得报告 runtime supported")
		}
	})
}

func TestCapabilitiesTrustStates(t *testing.T) {
	t.Run("no state", func(t *testing.T) {
		home := t.TempDir()
		setupInstalledCodex(t, home)
		if err := os.Remove(ConfigPath(home)); err != nil {
			t.Fatal(err)
		}
		caps := capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy()))
		got := mustCapability(t, caps, "hook:trust")
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("hook:trust = %+v，期望 unsupported", got)
		}
		assertReason(t, got, "untrusted")
		requireRuntimeNotSupported(t, caps)
	})
	t.Run("partial trust", func(t *testing.T) {
		home := t.TempDir()
		setupInstalledCodex(t, home)
		writeCodexConfig(t, home, trustedConfigBody(home, len(managedEvents)/2, -1))
		caps := capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy()))
		got := mustCapability(t, caps, "hook:trust")
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("hook:trust = %+v，期望 unsupported", got)
		}
		assertReason(t, got, "untrusted")
		requireRuntimeNotSupported(t, caps)
	})
	t.Run("disabled entry", func(t *testing.T) {
		home := t.TempDir()
		setupInstalledCodex(t, home)
		writeCodexConfig(t, home, trustedConfigBody(home, len(managedEvents), 4))
		caps := capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy()))
		got := mustCapability(t, caps, "hook:trust")
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("hook:trust = %+v，期望 unsupported", got)
		}
		assertReason(t, got, "untrusted")
		requireRuntimeNotSupported(t, caps)
	})
	t.Run("trusted but hooks changed", func(t *testing.T) {
		home := t.TempDir()
		setupInstalledCodex(t, home)
		data, err := os.ReadFile(HooksPath(home))
		if err != nil {
			t.Fatal(err)
		}
		tampered := strings.Replace(string(data), "--managed-by axivow", "--managed-by axivow --tampered", 1)
		if err := os.WriteFile(HooksPath(home), []byte(tampered), 0o600); err != nil {
			t.Fatal(err)
		}
		caps := capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy()))
		got := mustCapability(t, caps, "hook:trust")
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("hook:trust = %+v，期望 unsupported", got)
		}
		assertReason(t, got, "modified")
		if runtimeCapability := mustCapability(t, caps, "hook:runtime"); runtimeCapability.State != adapter.CapabilityUnknown {
			t.Fatalf("hook 定义变化后 hook:runtime = %+v，期望 unknown", runtimeCapability)
		}
	})
	t.Run("config unreadable", func(t *testing.T) {
		home := t.TempDir()
		setupInstalledCodex(t, home)
		if err := os.Remove(ConfigPath(home)); err != nil {
			t.Fatal(err)
		}
		// 用目录占位 config.toml：无论测试是否以 root 运行，读取都会失败。
		if err := os.Mkdir(ConfigPath(home), 0o700); err != nil {
			t.Fatal(err)
		}
		caps := capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy()))
		got := mustCapability(t, caps, "hook:trust")
		if got.State != adapter.CapabilityUnknown {
			t.Fatalf("hook:trust = %+v，期望 unknown", got)
		}
		if got.Reason == "" {
			t.Fatal("config.toml 不可读时必须报告原因")
		}
		requireRuntimeNotSupported(t, caps)
	})
}

func TestCapabilitiesTrustUsesActualHandlerIndex(t *testing.T) {
	home := t.TempDir()
	// 用户已有 PreToolUse 组：Axivow 安装器会把自有组追加为索引 1。
	userHooks := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo user-hook","commandWindows":"echo user-hook","timeout":5}]}]}}`
	writeHooksFile(t, HooksPath(home), userHooks)
	if err := InstallHooks(HooksPath(home), testExePath, testAxivowConfig, HookTimeouts{}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	hash := ExpectedHooksHash(testExePath, testAxivowConfig, HookTimeouts{})
	productPath := filepath.Join(t.TempDir(), "codex-integration.json")
	if err := WriteIntegrationState(productPath, NewIntegrationState(home, hash)); err != nil {
		t.Fatalf("WriteIntegrationState: %v", err)
	}

	positions, err := managedHandlerPositions(home)
	if err != nil {
		t.Fatalf("managedHandlerPositions: %v", err)
	}
	if positions["PreToolUse"] != "1:0" {
		t.Fatalf("PreToolUse 位置 = %q，期望 1:0（全部位置: %v）", positions["PreToolUse"], positions)
	}
	if positions["Stop"] != "0:0" {
		t.Fatalf("Stop 位置 = %q，期望 0:0", positions["Stop"])
	}

	writeCodexConfig(t, home, trustedConfigBodyWithPositions(home, len(managedEvents), -1, positions))
	caps := capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy()))
	if got := mustCapability(t, caps, "hook:trust"); got.State != adapter.CapabilitySupported {
		t.Fatalf("按真实 1:0 写入 trusted_hash 时 hook:trust = %+v，期望 supported", got)
	}
	if got := mustCapability(t, caps, "hook:integrity"); got.State != adapter.CapabilitySupported {
		t.Fatalf("hook:integrity = %+v，期望 supported", got)
	}

	// 只写 0:0（错误索引）时不能把 PreToolUse 误判为已信任。
	writeCodexConfig(t, home, trustedConfigBody(home, len(managedEvents), -1))
	got := mustCapability(t, capsByName(capabilitiesFor(home, "0.141.0", "", enabledPolicy())), "hook:trust")
	if got.State != adapter.CapabilityUnsupported {
		t.Fatalf("只写 0:0 时 hook:trust = %+v，期望 unsupported", got)
	}
	assertReason(t, got, "untrusted")
}

func TestCapabilitiesHookPolicyGating(t *testing.T) {
	home := t.TempDir()
	setupInstalledCodex(t, home)

	disabled := capsByName(capabilitiesFor(home, "0.141.0", "", disabledPolicy()))
	for _, name := range []string{"hook:runtime", "hook:install", "hook:sync:PreToolUse"} {
		got := mustCapability(t, disabled, name)
		if got.State != adapter.CapabilityUnsupported {
			t.Fatalf("%s = %+v，期望 unsupported", name, got)
		}
		assertReason(t, got, "禁用")
	}

	unknown := capsByName(capabilitiesFor(home, "0.141.0", "", hookPolicyState{Reason: "无法确认托管策略"}))
	for _, name := range []string{"hook:runtime", "hook:install"} {
		got := mustCapability(t, unknown, name)
		if got.State != adapter.CapabilityUnknown {
			t.Fatalf("%s = %+v，期望 unknown", name, got)
		}
		assertReason(t, got, "无法确认")
	}
}

func TestCapabilitiesEventActionsAndSurfaces(t *testing.T) {
	home := t.TempDir()
	setupInstalledCodex(t, home)
	caps := capsByName(capabilitiesFor(home, "0.164.0", "", enabledPolicy()))

	wantSync := map[string]adapter.CapabilityState{
		"hook:sync:PreToolUse":        adapter.CapabilitySupported,
		"hook:sync:PermissionRequest": adapter.CapabilityPendingReview,
		"hook:sync:UserPromptSubmit":  adapter.CapabilityPendingReview,
	}
	for name, wantState := range wantSync {
		got := mustCapability(t, caps, name)
		if got.State != wantState {
			t.Fatalf("%s = %+v，期望 %s", name, got, wantState)
		}
		if wantState == adapter.CapabilitySupported {
			if strings.Join(got.Actions, ",") != "observe,block" {
				t.Fatalf("%s actions = %v，期望 [observe block]", name, got.Actions)
			}
			continue
		}
		if len(got.Actions) != 0 {
			t.Fatalf("%s 非 supported 时不得声明动作：%v", name, got.Actions)
		}
		if !strings.Contains(got.Reason, "pending_review") {
			t.Fatalf("%s reason 未记录 pending_review：%q", name, got.Reason)
		}
	}

	for _, event := range observeEventNames {
		name := "hook:observe:" + event
		got := mustCapability(t, caps, name)
		if got.State != adapter.CapabilitySupported {
			t.Fatalf("%s = %+v，期望 supported", name, got)
		}
		if strings.Join(got.Actions, ",") != "observe" {
			t.Fatalf("%s actions = %v，期望 [observe]", name, got.Actions)
		}
	}

	for _, event := range modelRequestEventNames {
		capability := mustCapability(t, caps, "hook:observe:"+event)
		if capability.State != adapter.CapabilitySupported || strings.Join(capability.Actions, ",") != "observe" {
			t.Fatalf("模型请求 Hook 应仅支持观察: %+v", capability)
		}
		older := capsByName(capabilitiesFor(home, "0.163.0", "", enabledPolicy()))
		capability = mustCapability(t, older, "hook:observe:"+event)
		if capability.State != adapter.CapabilityUnsupported || len(capability.Actions) != 0 {
			t.Fatalf("旧版不应声明模型请求 Hook 支持: %+v", capability)
		}
	}

	cloud := mustCapability(t, caps, "hook:surface:cloud")
	if cloud.State != adapter.CapabilityUnsupported || cloud.Surface != capabilitySurfaceCloud {
		t.Fatalf("hook:surface:cloud = %+v", cloud)
	}
	if cloud.Reason == "" {
		t.Fatal("hook:surface:cloud 必须说明原因")
	}
}

func TestCapabilitiesSystemManagedHooks(t *testing.T) {
	home := t.TempDir()
	system := systemHookStatus{Path: "/etc/codex/hooks.json", Managed: true}
	caps := capsByName(capabilitiesForScope(home, "0.174.0", "", enabledPolicy(), ScopeSystem, system))
	trust := mustCapability(t, caps, "hook:trust")
	if trust.State != adapter.CapabilitySupported {
		t.Fatalf("系统托管 hooks 的 hook:trust = %+v，期望 supported", trust)
	}
	assertReason(t, trust, "系统托管 hooks（managed），无需用户信任")
	integrity := mustCapability(t, caps, "hook:integrity")
	if integrity.State != adapter.CapabilitySupported {
		t.Fatalf("系统托管 hooks 的 hook:integrity = %+v，期望 supported", integrity)
	}
	// 首事件证据仍是 runtime 的门槛：系统安装成功不等于事件已产生。
	if got := mustCapability(t, caps, "hook:runtime"); got.State == adapter.CapabilitySupported {
		t.Fatalf("首事件前 hook:runtime 不应 supported: %+v", got)
	}
}

func TestCapabilitiesSystemScopeMissingHooks(t *testing.T) {
	home := t.TempDir()
	system := systemHookStatus{Path: "/etc/codex/hooks.json", Managed: false}
	caps := capsByName(capabilitiesForScope(home, "0.174.0", "", enabledPolicy(), ScopeSystem, system))
	trust := mustCapability(t, caps, "hook:trust")
	if trust.State == adapter.CapabilitySupported {
		t.Fatalf("system scope 未安装系统 hooks 时 hook:trust 不应 supported: %+v", trust)
	}
	assertReason(t, trust, "pending_review")
	assertReason(t, trust, "system-install")
	if got := mustCapability(t, caps, "hook:integrity"); got.State == adapter.CapabilitySupported {
		t.Fatalf("system scope 未安装系统 hooks 时 hook:integrity 不应 supported: %+v", got)
	}
}

func TestCapabilitiesSystemScopeUnsupportedPlatform(t *testing.T) {
	home := t.TempDir()
	caps := capsByName(capabilitiesForScope(home, "0.174.0", "", enabledPolicy(), ScopeSystem, systemHookStatus{
		Err: fmt.Errorf("%w: windows", adapter.ErrProductUnsupported),
	}))
	trust := mustCapability(t, caps, "hook:trust")
	if trust.State == adapter.CapabilitySupported {
		t.Fatalf("不支持平台不应宣称 hook:trust supported: %+v", trust)
	}
	assertReason(t, trust, "无法确认")
}

func TestCapabilitiesUserScopeIgnoresSystemStatus(t *testing.T) {
	home := t.TempDir()
	setupInstalledCodex(t, home)
	caps := capsByName(capabilitiesForScope(home, "0.174.0", "", enabledPolicy(), ScopeUser, systemHookStatus{}))
	if got := mustCapability(t, caps, "hook:trust"); got.State != adapter.CapabilitySupported {
		t.Fatalf("用户级 trusted 安装的 hook:trust = %+v", got)
	}
}

func TestCapabilitiesMissingArtifactsAreHonest(t *testing.T) {
	home := t.TempDir()
	caps := capabilitiesFor(home, "0.141.0", "", enabledPolicy())
	if len(caps) == 0 {
		t.Fatal("缺少 hooks.json/状态文件时能力表不能为空")
	}
	byName := capsByName(caps)
	for _, name := range []string{"codex.version", "discovery:assets", "hook:runtime", "hook:install", "hook:trust", "hook:integrity", "hook:surface:cli", "hook:surface:exec", "hook:surface:cloud"} {
		if _, ok := byName[name]; !ok {
			t.Fatalf("能力表缺少 %q", name)
		}
	}
	for _, name := range []string{"hook:runtime", "hook:trust", "hook:integrity"} {
		got := byName[name]
		if got.State == adapter.CapabilitySupported {
			t.Fatalf("%s 在未安装时不应为 supported: %+v", name, got)
		}
		if got.Reason == "" {
			t.Fatalf("%s 必须说明原因", name)
		}
	}
	assertReason(t, byName["hook:runtime"], "pending_review")
	for _, capability := range caps {
		switch capability.State {
		case adapter.CapabilitySupported, adapter.CapabilityUnsupported, adapter.CapabilityUnknown,
			adapter.CapabilityPendingReview:
		default:
			t.Fatalf("%s 使用了非法状态 %q", capability.Name, capability.State)
		}
	}
}

func TestEventStateKeysCoverOfficialEvents(t *testing.T) {
	want := map[string]string{
		"SessionStart": "session_start", "SessionEnd": "session_end",
		"SubagentStart": "subagent_start", "SubagentStop": "subagent_stop",
		"PreToolUse": "pre_tool_use", "PermissionRequest": "permission_request",
		"PostToolUse": "post_tool_use", "PreCompact": "pre_compact",
		"PostCompact": "post_compact", "UserPromptSubmit": "user_prompt_submit",
		"Stop": "stop", "Interrupt": "interrupt",
		"PreModelRequest": "pre_model_request", "PostModelRequest": "post_model_request",
	}
	if len(eventStateKeys) != len(managedEvents) {
		t.Fatalf("event_key 数量 = %d，期望 %d", len(eventStateKeys), len(managedEvents))
	}
	for _, event := range managedEvents {
		if eventStateKey(event) != want[event] {
			t.Fatalf("%s event_key = %q，期望 %q", event, eventStateKey(event), want[event])
		}
	}
}
