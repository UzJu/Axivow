package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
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

	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0"); err != nil {
		t.Fatal(err)
	}
	after := capabilitiesFor(settings, "2.1.0", "", "cli", "")

	pre, _ := capabilityByName(after, "hook:PreToolUse")
	if pre.State != adapter.CapabilitySupported || !strings.Contains(strings.Join(pre.Actions, ","), "block") {
		t.Errorf("已安装后 PreToolUse = %#v，期望 supported + block", pre)
	}
	submit, _ := capabilityByName(after, "hook:UserPromptSubmit")
	if submit.State != adapter.CapabilityPendingReview || !strings.Contains(strings.Join(submit.Actions, ","), "block") {
		t.Errorf("已安装后 UserPromptSubmit = %#v，期望 pending_review + block（尚无真实客户端阻断证据）", submit)
	}
	fileChanged, _ := capabilityByName(after, "hook:FileChanged")
	if fileChanged.State != adapter.CapabilityPendingReview {
		t.Errorf("FileChanged 应为 pending_review/observe（已安装未验证），实际 state=%q", fileChanged.State)
	}
	if len(fileChanged.Actions) != 1 || fileChanged.Actions[0] != "observe" {
		t.Errorf("FileChanged actions = %v，期望 [observe]", fileChanged.Actions)
	}
	post, _ := capabilityByName(after, "hook:PostToolUse")
	if post.State != adapter.CapabilityPendingReview {
		t.Errorf("PostToolUse 应为 pending_review（已安装未验证），实际 %q", post.State)
	}
}

// M1 契约的 5 个同步事件在安装后都要声明 block 意图，但只有 PreToolUse 有
// 真实客户端 allow/deny 证据；其余保持 pending_review，不能进入 canary/执行。
func TestCapabilitiesAdvertiseM1SynchronousEvents(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0"); err != nil {
		t.Fatal(err)
	}
	caps := capabilitiesFor(settings, "2.1.0", "", "cli", "")
	wantStates := map[string]adapter.CapabilityState{
		"PreToolUse":        adapter.CapabilitySupported,
		"UserPromptSubmit":  adapter.CapabilityPendingReview,
		"PermissionRequest": adapter.CapabilityPendingReview,
		"ConfigChange":      adapter.CapabilityPendingReview,
		"PostToolBatch":     adapter.CapabilityPendingReview,
	}
	for event, wantState := range wantStates {
		capability, ok := capabilityByName(caps, "hook:"+event)
		if !ok {
			t.Fatalf("缺少能力 hook:%s", event)
		}
		if capability.State != wantState {
			t.Errorf("hook:%s state = %q，期望 %q", event, capability.State, wantState)
		}
		actions := strings.Join(capability.Actions, ",")
		if !strings.Contains(actions, "block") {
			t.Errorf("hook:%s actions = %v，期望包含 block", event, capability.Actions)
		}
		if wantState != adapter.CapabilitySupported && strings.TrimSpace(capability.Reason) == "" {
			t.Errorf("hook:%s 非 supported 时必须说明证据缺口", event)
		}
	}
}

// 生命周期用例已真实派发并入库的事件只按精确版本提升 observe；
// 同步控制点仍由 PreToolUse/pending_review 规则处理，其他事件保持 unknown。
func TestCapabilitiesObserveVerifiedVersions(t *testing.T) {
	cases := []struct {
		version string
		events  []string
	}{
		{"2.1.316", []string{
			"Setup", "InstructionsLoaded", "SessionStart", "SessionEnd", "PostToolUse",
			"PostToolUseFailure", "Stop", "StopFailure", "MessageDisplay", "PreCompact", "SubagentStart", "SubagentStop",
		}},
		{"2.1.309", []string{
			"Setup", "InstructionsLoaded", "SessionStart", "SessionEnd", "PostToolUse",
			"Stop", "MessageDisplay", "PreCompact", "SubagentStart", "SubagentStop",
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.version, func(t *testing.T) {
			dir := t.TempDir()
			settings := filepath.Join(dir, "settings.json")
			if err := Install(settings, exePath, "/etc/axivow/agent.yaml", testCase.version); err != nil {
				t.Fatal(err)
			}
			caps := capabilitiesFor(settings, testCase.version, "", "cli", "")
			for _, event := range testCase.events {
				capability, ok := capabilityByName(caps, "hook:"+event)
				if !ok {
					t.Fatalf("缺少能力 hook:%s", event)
				}
				if capability.State != adapter.CapabilitySupported {
					t.Errorf("hook:%s state = %q，期望 supported（%s 已真实派发并入库）", event, capability.State, testCase.version)
				}
				if len(capability.Actions) != 1 || capability.Actions[0] != "observe" {
					t.Errorf("hook:%s actions = %v，期望仅 [observe]", event, capability.Actions)
				}
				if capability.Reason != evidenceObserveVerified {
					t.Errorf("hook:%s reason 未注明观察证据", event)
				}
			}
		})
	}

	// 2.1.309 的用例未触发 PostToolUseFailure；该事件不得跟随提升。
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.309"); err != nil {
		t.Fatal(err)
	}
	caps := capabilitiesFor(settings, "2.1.309", "", "cli", "")
	failure, _ := capabilityByName(caps, "hook:PostToolUseFailure")
	if failure.State == adapter.CapabilitySupported {
		t.Errorf("2.1.309 的 PostToolUseFailure 不应在缺少真实触发证据时标 supported")
	}
	// 未在生命周期用例中触发的注册事件仍保持 unknown。
	for _, event := range []string{"FileChanged", "ConfigChange"} {
		capability, ok := capabilityByName(caps, "hook:"+event)
		if !ok {
			t.Fatalf("缺少能力 hook:%s", event)
		}
		if capability.State == adapter.CapabilitySupported {
			t.Errorf("hook:%s 不应在缺少真实触发证据时标 supported", event)
		}
	}
	// 观察证据不能外推到相邻版本：未验证版本只能是 pending_review，
	// 不能报 supported。
	other := capabilitiesFor(settings, "2.1.310", "", "cli", "")
	post, _ := capabilityByName(other, "hook:PostToolUse")
	if post.State != adapter.CapabilityPendingReview {
		t.Errorf("非验证版本的 PostToolUse state = %q，期望 pending_review", post.State)
	}
}

// 同步控制点即使已有真实观察派发证据，也必须保持 pending_review：观察成功
// 不等于阻断已验证。理由需区分“已观察、阻断未验证”与“完全未验证”。
func TestCapabilitiesSyncObservedEventKeepsPendingReview(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.316"); err != nil {
		t.Fatal(err)
	}
	caps := capabilitiesFor(settings, "2.1.316", "", "cli", "")
	submit, ok := capabilityByName(caps, "hook:UserPromptSubmit")
	if !ok {
		t.Fatal("缺少能力 hook:UserPromptSubmit")
	}
	if submit.State != adapter.CapabilityPendingReview {
		t.Errorf("UserPromptSubmit state = %q，期望 pending_review", submit.State)
	}
	if !strings.Contains(strings.Join(submit.Actions, ","), "block") {
		t.Errorf("UserPromptSubmit actions = %v，期望包含 block", submit.Actions)
	}
	if submit.Reason != evidenceSyncObserved {
		t.Errorf("UserPromptSubmit reason = %q，期望注明已真实派发观察", submit.Reason)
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

func writeClaudeCandidate(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte("stub"), mode); err != nil {
		t.Fatalf("写入候选文件 %s: %v", path, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("设置候选文件权限 %s: %v", path, err)
	}
}

func TestClaudeBinaryCandidatesKeepExistingOrder(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows 候选顺序由 claude_command_windows_test.go 覆盖")
	}
	home := filepath.Join(t.TempDir(), "alice")
	want := []string{
		filepath.Join(home, ".local", "bin", "claude"),
		filepath.Join(home, ".claude", "local", "claude"),
		filepath.Join(home, ".npm-global", "bin", "claude"),
		filepath.Join(home, ".bun", "bin", "claude"),
		"/opt/homebrew/bin/claude",
		"/usr/local/bin/claude",
		// discovery 包原先覆盖的系统路径，统一到同一份候选列表后保留。
		"/usr/bin/claude",
	}
	got := claudeBinaryCandidates(home)
	if len(got) != len(want) {
		t.Fatalf("候选数量 = %d，期望 %d：%v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("候选[%d] = %q，期望 %q", i, got[i], want[i])
		}
	}
}

func TestClaudeBinaryCandidatesSkipEmptyHome(t *testing.T) {
	for _, candidate := range claudeBinaryCandidates("") {
		if !filepath.IsAbs(candidate) {
			t.Errorf("home 为空时不应生成相对候选路径：%q", candidate)
		}
	}
}

func TestFirstClaudeBinarySkipsMissingDirectoriesAndNonExecutable(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing", "claude")
	directory := filepath.Join(dir, "claude-dir")
	if err := os.Mkdir(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(dir, "claude-plain")
	writeClaudeCandidate(t, plain, 0o600)
	launcher := filepath.Join(dir, "claude.cmd")
	writeClaudeCandidate(t, launcher, 0o755)

	if goruntime.GOOS == "windows" {
		// Windows 没有 Unix 执行位，候选存在且不是目录即视为可执行。
		if got := firstClaudeBinary([]string{missing, directory, plain}); got != plain {
			t.Errorf("解析 = %q，期望 %q", got, plain)
		}
		return
	}
	// 非 Windows：缺少执行位的普通文件被跳过，带执行位的 .cmd 候选可被解析。
	if got := firstClaudeBinary([]string{missing, directory, plain, launcher}); got != launcher {
		t.Errorf("解析 = %q，期望首个可执行候选 %q", got, launcher)
	}
	if got := firstClaudeBinary([]string{missing, directory, plain}); got != "" {
		t.Errorf("无可执行候选时应返回空，实际 %q", got)
	}
}

func TestClaudeCommandRunsLauncherDirectlyOffWindows(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows 的 .cmd 包装由 claude_command_windows_test.go 覆盖")
	}
	path := filepath.Join(t.TempDir(), "claude")
	cmd := claudeCommand(path, "--version")
	if cmd.Path != path {
		t.Errorf("cmd.Path = %q，期望 %q", cmd.Path, path)
	}
	wantArgs := []string{path, "--version"}
	if len(cmd.Args) != len(wantArgs) {
		t.Fatalf("cmd.Args = %v，期望 %v", cmd.Args, wantArgs)
	}
	for i := range wantArgs {
		if cmd.Args[i] != wantArgs[i] {
			t.Errorf("cmd.Args[%d] = %q，期望 %q", i, cmd.Args[i], wantArgs[i])
		}
	}
}

// TestClaudeInstanceIDIgnoresProcessPath：Hook（用户进程）与 Mods 处理
// （root 守护进程）的 PATH 不同，但必须得到同一个实例 ID，否则同一个
// native session 会被拆成多行 agent_sessions。
func TestClaudeInstanceIDIgnoresProcessPath(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("可执行位语义由 Windows 候选列表覆盖")
	}
	home := t.TempDir()
	homeBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(homeBin, 0o755); err != nil {
		t.Fatalf("创建 home bin: %v", err)
	}
	homeClaude := filepath.Join(homeBin, "claude")
	if err := os.WriteFile(homeClaude, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("写入 home claude: %v", err)
	}

	wantSum := sha256.Sum256([]byte(home + "|" + homeClaude))
	want := "claude-" + hex.EncodeToString(wantSum[:8])

	pathBin := t.TempDir()
	if err := os.WriteFile(filepath.Join(pathBin, "claude"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("写入 PATH claude: %v", err)
	}
	t.Setenv("PATH", pathBin)

	if got := ClaudeInstanceID(home); got != want {
		t.Fatalf("ClaudeInstanceID = %q，期望按 home 解析的 %q（不得采用调用进程 PATH）", got, want)
	}
	t.Setenv("PATH", t.TempDir())
	if got := ClaudeInstanceID(home); got != want {
		t.Fatalf("PATH 变化后 ClaudeInstanceID = %q，期望稳定的 %q", got, want)
	}
	if other := ClaudeInstanceID(t.TempDir()); other == want {
		t.Fatalf("不同 home 得到相同实例 ID %q", other)
	}
}
