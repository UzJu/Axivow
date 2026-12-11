package cline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// fakeClineHome 构造带 fake 扩展版本的 home；hooksEnabled 为 nil 时不写
// globalState.json（Cline 默认 true）。
func fakeClineHome(t *testing.T, version string, hooksEnabled *bool) string {
	t.Helper()
	home := t.TempDir()
	if version != "" {
		dir := filepath.Join(home, ".vscode", "extensions", clineExtensionID+"-"+version)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if hooksEnabled != nil {
		path := GlobalStatePath(home)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(map[string]any{"hooksEnabled": *hooksEnabled})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func boolPtr(value bool) *bool { return &value }

func capabilityByName(t *testing.T, home string) map[string]adapter.Capability {
	t.Helper()
	byName := map[string]adapter.Capability{}
	for _, capability := range Capabilities(home) {
		byName[capability.Name] = capability
	}
	return byName
}

func requireCapability(t *testing.T, byName map[string]adapter.Capability, name string) adapter.Capability {
	t.Helper()
	capability, ok := byName[name]
	if !ok {
		t.Fatalf("能力表缺少 %q", name)
	}
	return capability
}

func requireState(t *testing.T, capability adapter.Capability, want adapter.CapabilityState) {
	t.Helper()
	if capability.State != want {
		t.Fatalf("%s 状态 = %q，期望 %q（reason=%q）", capability.Name, capability.State, want, capability.Reason)
	}
	if want != adapter.CapabilitySupported && capability.Reason == "" {
		t.Fatalf("%s 非 supported 条目必须带 Reason: %+v", capability.Name, capability)
	}
}

func requireActions(t *testing.T, capability adapter.Capability, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(capability.Actions, want) {
		t.Fatalf("%s Actions = %v，期望 %v", capability.Name, capability.Actions, want)
	}
}

// TestCapabilitiesFullMatrix 覆盖 4.1.26 已接线版本：6 个事件只声明 observe
// （扩展表面未做真实阻断对照）、3 个未接线事件、运行表面与 kill:session。
func TestCapabilitiesFullMatrix(t *testing.T) {
	home := fakeClineHome(t, "4.1.26", nil)
	byName := capabilityByName(t, home)

	version := requireCapability(t, byName, "cline.version")
	requireState(t, version, adapter.CapabilitySupported)
	if version.ProductVersion != "4.1.26" {
		t.Fatalf("cline.version ProductVersion = %q", version.ProductVersion)
	}
	requireState(t, requireCapability(t, byName, "discovery:assets"), adapter.CapabilitySupported)

	install := requireCapability(t, byName, "hook:install")
	requireState(t, install, adapter.CapabilitySupported)

	runtimeCap := requireCapability(t, byName, "hook:runtime")
	requireState(t, runtimeCap, adapter.CapabilityUnknown)
	if !strings.Contains(runtimeCap.Reason, "尚未观测到事件") {
		t.Fatalf("hook:runtime reason = %q", runtimeCap.Reason)
	}

	// 4.1.26 只有源码核对证据，未做真实客户端派发验证，保持 pending_review；
	// 阻断能力只在 CLI tool_call 上有真实对照，扩展事件只声明 observe。
	for _, event := range ManagedHookEvents() {
		capability := requireCapability(t, byName, "hook:"+event)
		requireState(t, capability, adapter.CapabilityPendingReview)
		requireActions(t, capability, "observe")
	}

	// 声明但未接线的 3 个事件：出现在能力表，标注 unknown + 原因，且不进入事件目录。
	for _, event := range []string{"TaskResume", "Notification", "PreCompact"} {
		capability := requireCapability(t, byName, "hook:"+event)
		requireState(t, capability, adapter.CapabilityUnknown)
		if !strings.Contains(capability.Reason, "未接线") {
			t.Fatalf("%s reason = %q", capability.Name, capability.Reason)
		}
		if capability.Actions != nil {
			t.Fatalf("%s 未接线事件不应声明 Actions: %v", capability.Name, capability.Actions)
		}
		for _, wired := range ManagedHookEvents() {
			if wired == event {
				t.Fatalf("%s 不应进入安装事件目录（ManagedHookEvents）", event)
			}
		}
	}

	requireState(t, requireCapability(t, byName, "kill:session"), adapter.CapabilityUnsupported)

	// 未验证的版本不得宣称 vs-code 表面已支持；其他表面一律 unknown。
	requireState(t, requireCapability(t, byName, "hook:surface:vs-code"), adapter.CapabilityPendingReview)
	for _, surface := range []string{"cli", "jetbrains", "desktop"} {
		capability := requireCapability(t, byName, "hook:surface:"+surface)
		requireState(t, capability, adapter.CapabilityUnknown)
	}

	// 每个非 supported 条目都必须带原因。
	for _, capability := range byName {
		if capability.State != adapter.CapabilitySupported && capability.Reason == "" {
			t.Fatalf("%s 非 supported 但缺少 Reason", capability.Name)
		}
	}
}

// TestCapabilitiesVerifiedExtensionVersion 断言 4.1.28 在真实 VS Code 1.150.0
// 客户端验证过 6 个事件派发后，事件与 vs-code 表面标 supported，但只声明
// observe：扩展表面的 cancel:true 没有真实阻断对照。
func TestCapabilitiesVerifiedExtensionVersion(t *testing.T) {
	home := fakeClineHome(t, vsCodeVerifiedVersion, nil)
	byName := capabilityByName(t, home)

	for _, event := range ManagedHookEvents() {
		capability := requireCapability(t, byName, "hook:"+event)
		requireState(t, capability, adapter.CapabilitySupported)
		requireActions(t, capability, "observe")
		if capability.ProductVersion != vsCodeVerifiedVersion {
			t.Fatalf("%s ProductVersion = %q", capability.Name, capability.ProductVersion)
		}
	}
	surface := requireCapability(t, byName, "hook:surface:vs-code")
	requireState(t, surface, adapter.CapabilitySupported)
	requireActions(t, surface, "observe")
}

// TestCapabilitiesBelowMinimumVersion 断言 3.36.0 以下既不安装也不宣称运行时。
func TestCapabilitiesBelowMinimumVersion(t *testing.T) {
	home := fakeClineHome(t, "3.20.0", nil)
	byName := capabilityByName(t, home)

	requireState(t, requireCapability(t, byName, "cline.version"), adapter.CapabilitySupported)
	requireState(t, requireCapability(t, byName, "hook:install"), adapter.CapabilityUnsupported)
	requireState(t, requireCapability(t, byName, "hook:runtime"), adapter.CapabilityUnsupported)
	for _, event := range ManagedHookEvents() {
		capability := requireCapability(t, byName, "hook:"+event)
		requireState(t, capability, adapter.CapabilityUnsupported)
		if capability.Actions != nil {
			t.Fatalf("%s 版本不足时不应声明 Actions: %v", capability.Name, capability.Actions)
		}
	}
}

// TestCapabilitiesIntermediateVersionLeavesEventSetPendingReview 断言
// 3.36.0–4.1.26 之间允许安装，但逐事件能力在真实客户端验证前保持
// pending_review。
func TestCapabilitiesIntermediateVersionLeavesEventSetPendingReview(t *testing.T) {
	home := fakeClineHome(t, "4.0.0", nil)
	byName := capabilityByName(t, home)

	requireState(t, requireCapability(t, byName, "hook:install"), adapter.CapabilitySupported)
	for _, event := range ManagedHookEvents() {
		requireState(t, requireCapability(t, byName, "hook:"+event), adapter.CapabilityPendingReview)
	}
}

// TestCapabilitiesUnknownVersion 断言版本探测失败时版本能力上报 unknown，
// 但 Hook 事件按“未安装”上报 unsupported，不得 advertised 为可用阻断。
func TestCapabilitiesUnknownVersion(t *testing.T) {
	home := t.TempDir()
	byName := capabilityByName(t, home)

	version := requireCapability(t, byName, "cline.version")
	requireState(t, version, adapter.CapabilityUnknown)
	if version.Reason == "" {
		t.Fatal("cline.version 缺少原因")
	}
	requireState(t, requireCapability(t, byName, "hook:install"), adapter.CapabilityUnknown)
	requireState(t, requireCapability(t, byName, "hook:runtime"), adapter.CapabilityUnknown)
	for _, event := range ManagedHookEvents() {
		capability := requireCapability(t, byName, "hook:"+event)
		requireState(t, capability, adapter.CapabilityUnsupported)
		if len(capability.Actions) != 0 {
			t.Fatalf("%s 版本未知时不应声明动作: %v", capability.Name, capability.Actions)
		}
	}
}

// TestCapabilitiesHooksDisabled 断言 globalState hooksEnabled=false 时安装与运行时
// 都降级为 unknown，且原因明确指向用户开关。
func TestCapabilitiesHooksDisabled(t *testing.T) {
	home := fakeClineHome(t, "4.1.26", boolPtr(false))
	byName := capabilityByName(t, home)

	install := requireCapability(t, byName, "hook:install")
	requireState(t, install, adapter.CapabilityUnknown)
	if !strings.Contains(install.Reason, "hooksEnabled") {
		t.Fatalf("hook:install reason = %q", install.Reason)
	}
	runtimeCap := requireCapability(t, byName, "hook:runtime")
	requireState(t, runtimeCap, adapter.CapabilityUnknown)
	if !strings.Contains(runtimeCap.Reason, "关闭") {
		t.Fatalf("hook:runtime reason = %q", runtimeCap.Reason)
	}
	for _, event := range ManagedHookEvents() {
		capability := requireCapability(t, byName, "hook:"+event)
		requireState(t, capability, adapter.CapabilityUnknown)
		if len(capability.Actions) != 0 {
			t.Fatalf("%s hooks 关闭时不应声明动作: %v", capability.Name, capability.Actions)
		}
	}

	// 旧证据不能覆盖当前“已关闭”的事实：Hook 已经不会再执行。
	statePath := RuntimeStatePath(filepath.Join(home, clineStateDirName))
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(runtimeState{Schema: runtimeStateSchema, LastHookEventAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	runtimeCap = requireCapability(t, capabilityByName(t, home), "hook:runtime")
	requireState(t, runtimeCap, adapter.CapabilityUnknown)
	if !strings.Contains(runtimeCap.Reason, "关闭") {
		t.Fatalf("hooks 关闭时 hook:runtime reason = %q", runtimeCap.Reason)
	}
}

// TestCapabilitiesRuntimeEvidenceFlips 断言收到首个事件后 hook:runtime 变为
// supported；缺失或损坏的证据文件都保持 unknown。
func TestCapabilitiesRuntimeEvidenceFlips(t *testing.T) {
	home := fakeClineHome(t, "4.1.26", nil)
	statePath := RuntimeStatePath(filepath.Join(home, ".axivow"))
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	evidence := runtimeState{Schema: runtimeStateSchema, LastHookEventAt: time.Now().UTC().Add(-2 * time.Minute)}
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	runtimeCap := requireCapability(t, capabilityByName(t, home), "hook:runtime")
	requireState(t, runtimeCap, adapter.CapabilitySupported)
	requireActions(t, runtimeCap, "observe")

	if err := os.WriteFile(statePath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	requireState(t, requireCapability(t, capabilityByName(t, home), "hook:runtime"), adapter.CapabilityUnknown)
}

// TestCapabilitiesDiscoveryFailureIsUnknown 断言发现不完整时 discovery:assets
// 降级为 unknown，而不是当作成功。
func TestCapabilitiesDiscoveryFailureIsUnknown(t *testing.T) {
	caps := capabilitiesFor("4.1.26", "", hooksSwitch{enabled: true, known: true}, false, runtimeState{}, false, cliEvidence{})
	byName := map[string]adapter.Capability{}
	for _, capability := range caps {
		byName[capability.Name] = capability
	}
	requireState(t, requireCapability(t, byName, "discovery:assets"), adapter.CapabilityUnknown)
}

// TestHandleHookRecordsRuntimeEvidence 断言扩展事件成功解析后写入
// <stateDir>/cline-runtime.json，且一分钟内重复事件不重写文件。
func TestHandleHookRecordsRuntimeEvidence(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	input := jsonInput(t, clineInput(eventTaskStart, map[string]any{
		"taskStart": map[string]any{"taskMetadata": map[string]string{"ulid": "ulid-1"}},
	}))
	if _, err := runClineHook(t, runtime.DefaultObservePolicy(), input, spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	statePath := RuntimeStatePath(filepath.Dir(spool))
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("运行时证据文件应存在: %v", err)
	}
	var evidence runtimeState
	if err := json.Unmarshal(data, &evidence); err != nil {
		t.Fatalf("解析运行时证据: %v", err)
	}
	if evidence.Schema != runtimeStateSchema || evidence.LastHookEventAt.IsZero() {
		t.Fatalf("运行时证据内容错误: %+v", evidence)
	}
	if delta := time.Since(evidence.LastHookEventAt); delta < 0 || delta > 2*time.Minute {
		t.Fatalf("last_hook_event_at 不合理: %v", delta)
	}

	before, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runClineHook(t, runtime.DefaultObservePolicy(), input, spool); err != nil {
		t.Fatalf("第二次 HandleHook: %v", err)
	}
	after, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("一分钟内不应重写运行时证据：%v -> %v", before.ModTime(), after.ModTime())
	}
}

// TestHandleHookSkipsEvidenceForSDKEvents 断言 SDK/CLI 事件不冒充扩展表面运行证据。
func TestHandleHookSkipsEvidenceForSDKEvents(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	input := jsonInput(t, map[string]any{
		"clineVersion":   "3.0.74",
		"hookName":       "tool_call",
		"timestamp":      "1761900002400",
		"taskId":         "task-cli-1",
		"workspaceRoots": []string{"/home/dev/acme-api"},
		"model":          map[string]any{"provider": "anthropic", "slug": "claude-sonnet-4-5"},
	})
	if _, err := runClineHook(t, runtime.DefaultObservePolicy(), input, spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if _, err := os.Stat(RuntimeStatePath(filepath.Dir(spool))); !os.IsNotExist(err) {
		t.Fatalf("CLI 事件不应写扩展运行时证据: %v", err)
	}
}

// TestHandleHookEvidenceWriteFailureDoesNotFailHook 断言证据写入失败不影响 fail-open。
func TestHandleHookEvidenceWriteFailureDoesNotFailHook(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(blocker, "events.jsonl")
	input := jsonInput(t, clineInput(eventTaskStart, nil))
	if _, err := runClineHook(t, runtime.DefaultObservePolicy(), input, spool); err != nil {
		t.Fatalf("证据/spool 写入失败不应让 Hook 返回错误: %v", err)
	}
}
