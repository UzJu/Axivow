package cursor

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// fakeCursorAgent 在临时 PATH 中放置固定版本的假 cursor-agent，并屏蔽宿主机
// 的 Cursor.app，保证版本探测结果只来自测试夹具。
func fakeCursorAgent(t *testing.T, version string) {
	t.Helper()
	binDir := t.TempDir()
	writeScript(t, binDir, "cursor-agent", "#!/bin/sh\necho \"cursor-agent "+version+"\"\n")
	t.Setenv("PATH", binDir)
	useInfoPlist(t, filepath.Join(t.TempDir(), "missing-Info.plist"))
}

// undetectableCursor 让 PATH 中没有 cursor-agent，Info.plist 也不存在。
func undetectableCursor(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	useInfoPlist(t, filepath.Join(t.TempDir(), "missing-Info.plist"))
}

func capabilityMap(caps []adapter.Capability) map[string]adapter.Capability {
	byName := make(map[string]adapter.Capability, len(caps))
	for _, capability := range caps {
		byName[capability.Name] = capability
	}
	return byName
}

func requireCapability(t *testing.T, caps []adapter.Capability, name string) adapter.Capability {
	t.Helper()
	capability, ok := capabilityMap(caps)[name]
	if !ok {
		t.Fatalf("缺少能力 %q", name)
	}
	return capability
}

func requireState(t *testing.T, capability adapter.Capability, want adapter.CapabilityState) {
	t.Helper()
	if capability.State != want {
		t.Fatalf("%s 状态 = %q（%s），期望 %q", capability.Name, capability.State, capability.Reason, want)
	}
	if want != adapter.CapabilitySupported && strings.TrimSpace(capability.Reason) == "" {
		t.Fatalf("%s 非 supported 时必须带 reason", capability.Name)
	}
}

func writeTestState(t *testing.T, home string, state IntegrationState) string {
	t.Helper()
	path := IntegrationStatePath(home)
	if err := WriteIntegrationState(path, state); err != nil {
		t.Fatalf("写入状态文件: %v", err)
	}
	return path
}

func TestCapabilitiesVersionGate(t *testing.T) {
	tests := []struct {
		name             string
		version          string
		detectable       bool
		wantVersion      string
		wantVersionState adapter.CapabilityState
		wantRuntime      adapter.CapabilityState
		wantInstall      adapter.CapabilityState
		wantEventCap     adapter.CapabilityState
	}{
		{"2.9", "2.9.0", true, "2.9.0", adapter.CapabilitySupported, adapter.CapabilityUnsupported, adapter.CapabilityUnsupported, adapter.CapabilityUnsupported},
		{"3.0", "3.0.0", true, "3.0.0", adapter.CapabilitySupported, adapter.CapabilityPendingReview, adapter.CapabilityUnsupported, adapter.CapabilitySupported},
		{"3.22", "3.22.12", true, "3.22.12", adapter.CapabilitySupported, adapter.CapabilityPendingReview, adapter.CapabilityUnsupported, adapter.CapabilitySupported},
		{"undetectable", "", false, "", adapter.CapabilityUnknown, adapter.CapabilityUnknown, adapter.CapabilityUnsupported, adapter.CapabilityUnknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.detectable {
				fakeCursorAgent(t, tc.version)
			} else {
				undetectableCursor(t)
			}
			home := t.TempDir()
			caps := Capabilities(home)

			version := requireCapability(t, caps, "cursor.version")
			requireState(t, version, tc.wantVersionState)
			if version.ProductVersion != tc.wantVersion {
				t.Fatalf("cursor.version product_version = %q，期望 %q", version.ProductVersion, tc.wantVersion)
			}

			// 没有安装状态时无法证明 enabled/scope，安装能力不得宣称 supported。
			requireState(t, requireCapability(t, caps, "hook:install:user"), tc.wantInstall)
			requireState(t, requireCapability(t, caps, "hook:install:project"), tc.wantInstall)

			runtimeCap := requireCapability(t, caps, "hook:runtime")
			requireState(t, runtimeCap, tc.wantRuntime)
			if tc.wantRuntime == adapter.CapabilityPendingReview && !strings.Contains(runtimeCap.Reason, "等待首个 Cursor hook 事件") {
				t.Fatalf("pending_review reason = %q", runtimeCap.Reason)
			}

			enforce := requireCapability(t, caps, "hook:enforce:preToolUse")
			requireState(t, enforce, tc.wantEventCap)
			observe := requireCapability(t, caps, "hook:observe:sessionStart")
			requireState(t, observe, tc.wantEventCap)
			if tc.wantEventCap != adapter.CapabilitySupported && len(enforce.Actions) != 0 {
				t.Fatalf("版本不达标时不得声明动作：%v", enforce.Actions)
			}
		})
	}
}

func TestCapabilitiesPrefersInstalledProductVersion(t *testing.T) {
	// 安装记录里的版本优先于现场探测：升级探测结果不能掩盖门禁拒绝。
	fakeCursorAgent(t, "3.22.12")
	home := t.TempDir()
	state := NewIntegrationState("2.9.0")
	state.Enabled = true
	state.Scope = "user"
	writeTestState(t, home, state)

	caps := Capabilities(home)
	version := requireCapability(t, caps, "cursor.version")
	if version.ProductVersion != "2.9.0" {
		t.Fatalf("product_version = %q，期望安装状态中的 2.9.0", version.ProductVersion)
	}
	requireState(t, requireCapability(t, caps, "hook:runtime"), adapter.CapabilityUnsupported)
	requireState(t, requireCapability(t, caps, "hook:enforce:beforeShellExecution"), adapter.CapabilityUnsupported)
}

func TestCapabilitiesInstallFollowsScope(t *testing.T) {
	fakeCursorAgent(t, "3.0.0")
	projectRoot := filepath.Join(t.TempDir(), "workspace")
	projectState := []ProjectState{{Root: projectRoot, Path: ProjectHooksPath(projectRoot)}}

	tests := []struct {
		name        string
		scope       string
		enabled     bool
		projects    []ProjectState
		wantUser    adapter.CapabilityState
		wantProject adapter.CapabilityState
		reasonPart  string
	}{
		{"both", "both", true, projectState, adapter.CapabilitySupported, adapter.CapabilitySupported, ""},
		{"user-only", "user", true, nil, adapter.CapabilitySupported, adapter.CapabilityUnsupported, "scope"},
		{"project-only", "project", true, projectState, adapter.CapabilityUnsupported, adapter.CapabilitySupported, "scope"},
		{"disabled", "both", false, projectState, adapter.CapabilityUnsupported, adapter.CapabilityUnsupported, "enabled"},
		{"no-project-root", "project", true, nil, adapter.CapabilityUnsupported, adapter.CapabilityUnsupported, "项目根"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			state := NewIntegrationState("3.0.0")
			state.Enabled = tc.enabled
			state.Scope = tc.scope
			state.UserPath = HooksPath(home)
			state.Projects = tc.projects
			writeTestState(t, home, state)

			caps := Capabilities(home)
			user := requireCapability(t, caps, "hook:install:user")
			project := requireCapability(t, caps, "hook:install:project")
			requireState(t, user, tc.wantUser)
			requireState(t, project, tc.wantProject)

			if tc.reasonPart != "" {
				reason := user.Reason + project.Reason
				if !strings.Contains(reason, tc.reasonPart) {
					t.Fatalf("安装能力 reason 未说明 %q：user=%q project=%q", tc.reasonPart, user.Reason, project.Reason)
				}
			}
			if tc.wantProject == adapter.CapabilitySupported {
				if !strings.Contains(project.Reason, "项目根") && !strings.Contains(project.Reason, "已安装") {
					t.Fatalf("project install reason = %q", project.Reason)
				}
			}
		})
	}
}

func TestCapabilitiesRuntimeFlipsAfterHookEvent(t *testing.T) {
	fakeCursorAgent(t, "3.0.0")
	home := t.TempDir()
	state := NewIntegrationState("3.0.0")
	state.Enabled = true
	state.Scope = "user"
	state.UserPath = HooksPath(home)
	statePath := writeTestState(t, home, state)

	runtimeCap := requireCapability(t, Capabilities(home), "hook:runtime")
	requireState(t, runtimeCap, adapter.CapabilityPendingReview)
	if !strings.Contains(runtimeCap.Reason, "等待首个 Cursor hook 事件") {
		t.Fatalf("hook:runtime reason = %q", runtimeCap.Reason)
	}

	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	input := hookPayload(t, eventSessionStart, map[string]any{"is_background_agent": false})
	if err := HandleHookWithOptions(strings.NewReader(input), io.Discard, agentruntime.Policy{}, spoolPath, "cursor-test", RuntimeOptions{
		RedactAllowUpdatedInput: true,
		StatePath:               statePath,
	}); err != nil {
		t.Fatalf("HandleHookWithOptions: %v", err)
	}

	updated, err := ReadIntegrationState(statePath)
	if err != nil || updated == nil || updated.LastHookEventAt == nil {
		t.Fatalf("首个事件后应写入 last_hook_event_at：state=%+v err=%v", updated, err)
	}
	runtimeCap = requireCapability(t, Capabilities(home), "hook:runtime")
	requireState(t, runtimeCap, adapter.CapabilitySupported)
}

// TestCapabilitiesRuntimeUsesEvidenceFallback：状态文件由 root 安装者写入而
// 无法被 Hook 进程改写时，spool 同目录的证据文件必须让 hook:runtime 脱离
// pending_review。
func TestCapabilitiesRuntimeUsesEvidenceFallback(t *testing.T) {
	fakeCursorAgent(t, "3.0.0")
	home := t.TempDir()
	state := NewIntegrationState("3.0.0")
	state.Enabled = true
	state.Scope = "user"
	state.UserPath = HooksPath(home)
	statePath := writeTestState(t, home, state)

	evidencePath := EvidencePathFor(filepath.Join(t.TempDir(), "events.jsonl"))
	if err := RecordHookEvidence(evidencePath, time.Now().UTC()); err != nil {
		t.Fatalf("RecordHookEvidence: %v", err)
	}

	caps := CapabilitiesFor(home, statePath, evidencePath)
	runtimeCap := requireCapability(t, caps, "hook:runtime")
	requireState(t, runtimeCap, adapter.CapabilitySupported)
	if !strings.Contains(runtimeCap.Reason, "已收到 Cursor hook 事件") {
		t.Fatalf("hook:runtime reason = %q", runtimeCap.Reason)
	}

	// 没有证据路径时仍按 pending_review 上报，不得凭空猜测。
	runtimeCap = requireCapability(t, CapabilitiesFor(home, statePath, ""), "hook:runtime")
	requireState(t, runtimeCap, adapter.CapabilityPendingReview)
}

func TestCapabilitiesIntegrityFourStates(t *testing.T) {
	const (
		exePath    = "/usr/local/bin/axivow-agent"
		configPath = "/etc/axivow/agent.yaml"
	)
	opts := HookOptions{Scope: HookScopeUser}

	tests := []struct {
		name       string
		prepare    func(t *testing.T, home string, state *IntegrationState)
		wantState  adapter.CapabilityState
		reasonPart string
	}{
		{
			name: "ok",
			prepare: func(t *testing.T, home string, state *IntegrationState) {
				state.UserPath = HooksPath(home)
				if err := InstallHooks(state.UserPath, exePath, configPath, opts); err != nil {
					t.Fatalf("安装测试 hooks: %v", err)
				}
				state.HooksHash = ExpectedHooksHash(exePath, configPath, opts)
			},
			wantState:  adapter.CapabilitySupported,
			reasonPart: "ok",
		},
		{
			name: "missing",
			prepare: func(t *testing.T, home string, state *IntegrationState) {
				state.UserPath = HooksPath(home)
				state.HooksHash = "unused"
			},
			wantState:  adapter.CapabilityUnknown,
			reasonPart: "missing",
		},
		{
			name: "modified",
			prepare: func(t *testing.T, home string, state *IntegrationState) {
				state.UserPath = HooksPath(home)
				if err := InstallHooks(state.UserPath, exePath, configPath, opts); err != nil {
					t.Fatalf("安装测试 hooks: %v", err)
				}
				state.HooksHash = ExpectedHooksHash("/opt/other/axivow-agent", configPath, opts)
			},
			wantState:  adapter.CapabilityUnknown,
			reasonPart: "modified",
		},
		{
			name: "foreign",
			prepare: func(t *testing.T, home string, state *IntegrationState) {
				state.UserPath = HooksPath(home)
				if err := os.MkdirAll(filepath.Dir(state.UserPath), 0o755); err != nil {
					t.Fatalf("创建 hooks 目录: %v", err)
				}
				content := `{"version":1,"hooks":{"sessionStart":[{"command":"echo user-owned"}]}}`
				if err := os.WriteFile(state.UserPath, []byte(content), 0o644); err != nil {
					t.Fatalf("写入用户 hooks: %v", err)
				}
				state.HooksHash = "unused"
			},
			wantState:  adapter.CapabilityUnknown,
			reasonPart: "foreign",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fakeCursorAgent(t, "3.0.0")
			home := t.TempDir()
			state := NewIntegrationState("3.0.0")
			state.Enabled = true
			state.Scope = "user"
			tc.prepare(t, home, &state)
			writeTestState(t, home, state)

			integrity := requireCapability(t, Capabilities(home), "hook:integrity")
			requireState(t, integrity, tc.wantState)
			if !strings.Contains(integrity.Reason, tc.reasonPart) {
				t.Fatalf("hook:integrity reason = %q，未包含 %q", integrity.Reason, tc.reasonPart)
			}
		})
	}

	t.Run("no-state", func(t *testing.T) {
		fakeCursorAgent(t, "3.0.0")
		integrity := requireCapability(t, Capabilities(t.TempDir()), "hook:integrity")
		requireState(t, integrity, adapter.CapabilityUnknown)
		if !strings.Contains(integrity.Reason, "missing") {
			t.Fatalf("无状态时 hook:integrity reason = %q", integrity.Reason)
		}
	})
}

func TestCapabilitiesEventMatrix(t *testing.T) {
	fakeCursorAgent(t, "3.22.12")
	home := t.TempDir()
	state := NewIntegrationState("3.22.12")
	state.Enabled = true
	state.Scope = "both"
	writeTestState(t, home, state)
	caps := capabilityMap(Capabilities(home))

	enforce := []string{
		eventPreToolUse, eventSubagentStart, eventBeforeShellExecution,
		eventBeforeMCPExecution, eventBeforeReadFile, eventBeforeTabFileRead,
		eventBeforeSubmitPrompt,
	}
	for _, event := range enforce {
		capability, ok := caps["hook:enforce:"+event]
		if !ok {
			t.Fatalf("缺少同步控制点 %q", event)
		}
		requireState(t, capability, adapter.CapabilitySupported)
		want := []string{"observe", "block"}
		if event == eventPreToolUse {
			want = []string{"observe", "block", "redact"}
		}
		if strings.Join(capability.Actions, ",") != strings.Join(want, ",") {
			t.Fatalf("%s actions = %v，期望 %v", event, capability.Actions, want)
		}
		if capability.NativeSince != hooksIntroducedVersion {
			t.Fatalf("%s native_since = %q", event, capability.NativeSince)
		}
	}

	observe := []string{
		eventSessionStart, eventSessionEnd, eventPostToolUse, eventPostToolUseFailure,
		eventSubagentStop, eventAfterShellExecution, eventAfterMCPExecution,
		eventAfterFileEdit, eventPreCompact, eventStop, eventAfterAgentResponse,
		eventAfterAgentThought, eventAfterTabFileEdit, eventWorkspaceOpen,
	}
	for _, event := range observe {
		capability, ok := caps["hook:observe:"+event]
		if !ok {
			t.Fatalf("缺少观察事件 %q", event)
		}
		requireState(t, capability, adapter.CapabilitySupported)
		if strings.Join(capability.Actions, ",") != "observe" {
			t.Fatalf("%s actions = %v", event, capability.Actions)
		}
	}

	eventCaps := 0
	for name := range caps {
		if strings.HasPrefix(name, "hook:enforce:") || strings.HasPrefix(name, "hook:observe:") {
			eventCaps++
		}
	}
	if eventCaps != len(enforce)+len(observe) || eventCaps != len(ManagedEvents()) {
		t.Fatalf("事件能力数 = %d，期望 %d", eventCaps, len(ManagedEvents()))
	}

	ask := requireCapability(t, Capabilities(home), "hook:ask")
	requireState(t, ask, adapter.CapabilityUnsupported)
}

func TestCapabilitiesSurfacesTrustConflictAndFailClosed(t *testing.T) {
	fakeCursorAgent(t, "3.0.0")
	home := t.TempDir()
	state := NewIntegrationState("3.0.0")
	state.Enabled = true
	state.Scope = "both"
	state.FailClosed = true
	writeTestState(t, home, state)
	caps := Capabilities(home)

	trust := requireCapability(t, caps, "hook:workspace_trust")
	requireState(t, trust, adapter.CapabilityUnknown)

	desktop := requireCapability(t, caps, "hook:surface:desktop")
	requireState(t, desktop, adapter.CapabilityUnknown)
	cli := requireCapability(t, caps, "hook:surface:cli")
	requireState(t, cli, adapter.CapabilityUnknown)
	cloud := requireCapability(t, caps, "hook:surface:cloud")
	requireState(t, cloud, adapter.CapabilityUnsupported)

	conflict := requireCapability(t, caps, "hook:conflict:third_party_import")
	requireState(t, conflict, adapter.CapabilitySupported)

	failClosed := requireCapability(t, caps, "hook:fail_closed")
	requireState(t, failClosed, adapter.CapabilitySupported)
	if !strings.Contains(failClosed.Reason, "on") {
		t.Fatalf("fail_closed=on reason = %q", failClosed.Reason)
	}

	state.FailClosed = false
	writeTestState(t, home, state)
	failClosed = requireCapability(t, Capabilities(home), "hook:fail_closed")
	if !strings.Contains(failClosed.Reason, "off") {
		t.Fatalf("fail_closed=off reason = %q", failClosed.Reason)
	}

	noState := Capabilities(t.TempDir())
	requireState(t, requireCapability(t, noState, "hook:fail_closed"), adapter.CapabilityUnknown)
}

func TestRecordHookEventAtKeepsPermissionsAndIsConcurrent(t *testing.T) {
	fakeCursorAgent(t, "3.0.0")
	home := t.TempDir()
	state := NewIntegrationState("3.0.0")
	state.Enabled = true
	state.Scope = "user"
	statePath := writeTestState(t, home, state)

	if runtime.GOOS != "windows" {
		info, err := os.Stat(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Fatalf("状态文件权限 = %o，期望 644", info.Mode().Perm())
		}
		dirInfo, err := os.Stat(filepath.Dir(statePath))
		if err != nil {
			t.Fatal(err)
		}
		if dirInfo.Mode().Perm() != 0o755 {
			t.Fatalf("状态目录权限 = %o，期望 755", dirInfo.Mode().Perm())
		}
	}

	inputs := make([]string, 8)
	spools := make([]string, 8)
	for i := range inputs {
		inputs[i] = hookPayload(t, eventSessionStart, map[string]any{
			"is_background_agent": false,
			"generation_id":       "gen-" + string(rune('a'+i)),
		})
		spools[i] = filepath.Join(t.TempDir(), "events.jsonl")
	}
	var wg sync.WaitGroup
	for i := range inputs {
		wg.Add(1)
		go func(input, spoolPath string) {
			defer wg.Done()
			_ = HandleHookWithOptions(strings.NewReader(input), io.Discard, agentruntime.Policy{}, spoolPath, "cursor-test", RuntimeOptions{
				RedactAllowUpdatedInput: true,
				StatePath:               statePath,
			})
		}(inputs[i], spools[i])
	}
	wg.Wait()

	updated, err := ReadIntegrationState(statePath)
	if err != nil || updated == nil || updated.LastHookEventAt == nil {
		t.Fatalf("并发写入后状态不可读：state=%+v err=%v", updated, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Fatalf("并发写入后状态文件权限 = %o，期望 644", info.Mode().Perm())
		}
	}
}
