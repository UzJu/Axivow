package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func TestHandleCommandJournalDeduplicatesReplay(t *testing.T) {
	app, priv := newCommandTestApp(t)
	app.scanNow = make(chan struct{}, 4)
	cmd := &agentv1.ControlCommand{
		CommandId:          "cmd-dup-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "scan",
		RequiredCapability: "agent:scan",
		Nonce:              "nonce-dup-1",
	}
	signCommandForTest(t, priv, cmd)

	first := app.handleCommand(cmd)
	if first.Status != agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED {
		t.Fatalf("first status = %v (%s)", first.Status, first.Reason)
	}
	if len(app.scanNow) != 1 {
		t.Fatalf("首次执行应触发一次扫描，queued=%d", len(app.scanNow))
	}
	second := app.handleCommand(cmd)
	if second.Status != first.Status || second.Reason != first.Reason || second.CompletedAtUnixNano != first.CompletedAtUnixNano {
		t.Fatalf("重复命令必须返回历史结果：first=%+v second=%+v", first, second)
	}
	if len(app.scanNow) != 1 {
		t.Fatalf("重复命令不得再次执行副作用，queued=%d", len(app.scanNow))
	}
	journal, err := app.commandJournal()
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := journal.lookup(cmd.CommandId, cmd.Nonce); err != nil || !found {
		t.Fatalf("journal lookup found=%v err=%v", found, err)
	}
}

func TestHandleCommandRejectsCorruptJournalAndDoesNotExecute(t *testing.T) {
	app, priv := newCommandTestApp(t)
	app.scanNow = make(chan struct{}, 4)
	if err := os.WriteFile(filepath.Join(app.config.IdentityDirPath(), commandJournalFileName), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := &agentv1.ControlCommand{
		CommandId:          "cmd-corrupt-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "scan",
		RequiredCapability: "agent:scan",
		Nonce:              "nonce-corrupt-1",
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_FAILED {
		t.Fatalf("status = %v, want FAILED", result.Status)
	}
	if !strings.Contains(result.Reason, "日志") {
		t.Fatalf("reason = %q, want 明确说明日志损坏", result.Reason)
	}
	if len(app.scanNow) != 0 {
		t.Fatalf("日志损坏时必须拒绝执行，queued=%d", len(app.scanNow))
	}
}

func TestHandleCommandRecordsFailedAndUnsupportedResults(t *testing.T) {
	app, priv := newCommandTestApp(t)
	cmd := &agentv1.ControlCommand{
		CommandId:  "cmd-unsupported-1",
		Action:     agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:   "sess-1",
		Reason:     "scan",
		Nonce:      "nonce-unsupported-1",
	}
	signCommandForTest(t, priv, cmd)

	first := app.handleCommand(cmd)
	if first.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("first status = %v (%s)", first.Status, first.Reason)
	}
	journal, err := app.commandJournal()
	if err != nil {
		t.Fatal(err)
	}
	recorded, found, err := journal.lookup(cmd.CommandId, cmd.Nonce)
	if err != nil || !found {
		t.Fatalf("unsupported 结果必须写入日志：found=%v err=%v", found, err)
	}
	if recorded.Status != first.Status {
		t.Fatalf("recorded status = %v, want %v", recorded.Status, first.Status)
	}
	second := app.handleCommand(cmd)
	if second.Status != first.Status || second.Reason != first.Reason {
		t.Fatalf("重复命令必须返回历史 unsupported 结果：%+v", second)
	}
}

func TestCommandSignPayloadV3Golden(t *testing.T) {
	params := stringDetails(map[string]string{"b": "2", "a": "1"})
	cmd := &agentv1.ControlCommand{
		CommandId:          "cmd-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "scan",
		ExpiresAtUnixNano:  2000,
		Parameters:         params,
		OrganizationId:     "org-1",
		InstallationId:     "inst-1",
		Product:            "claude-code",
		IssuedAtUnixNano:   1000,
		Nonce:              "nonce-1",
		ParamsHash:         commandParamsHash(params),
		RequiredCapability: "agent:scan",
		KeyId:              "key-1",
	}
	want := "axivow-command-v3\norg-1\ninst-1\ncmd-1\n4\n1\nep-1\nclaude-code\n1000\n2000\nnonce-1\n" +
		cmd.ParamsHash + "\nagent:scan\nkey-1\nscan\n{\"a\":\"1\",\"b\":\"2\"}"
	if got := string(commandSignPayloadV3(cmd)); got != want {
		t.Fatalf("v3 payload = %q\nwant %q", got, want)
	}
}

func TestHandleCommandKillSessionReportsPartial(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "kill:session", State: adapter.CapabilitySupported}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	goodHome := t.TempDir()
	expiredHome := t.TempDir()
	fakeSessionHomes(t, goodHome, expiredHome)
	recordClientSessionPID(t, goodHome, "native-partial", agentruntime.ProductCodex, 66001)
	writeRawSessionRecord(t, expiredHome, "native-partial", map[string]any{
		"session_id":  "native-partial",
		"product":     agentruntime.ProductCodex,
		"pid":         66002,
		"pid_kind":    agentruntime.PIDKindClient,
		"observed_at": time.Now().Add(-2 * agentruntime.SessionPIDMaxAge).UTC(),
	})
	killed := fakeProcessTable(t, []platform.Process{
		proc(66001, 1, "codex"),
		proc(66002, 1, "codex"),
	})
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-session-partial",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "native-partial",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_PARTIAL {
		t.Fatalf("status = %v (%s), want PARTIAL", result.Status, result.Reason)
	}
	if !result.Partial {
		t.Fatal("partial 结果必须设置 partial=true")
	}
	if !reflect.DeepEqual(*killed, []int{66001}) {
		t.Fatalf("killed = %v, want [66001]", *killed)
	}
	if result.Evidence == nil || result.Evidence.SubjectType != "session" || result.Evidence.SubjectId != "native-partial" {
		t.Fatalf("evidence = %+v, want session/native-partial", result.Evidence)
	}
	if got := result.Evidence.Details.GetFields()["session_id"].GetStringValue(); got != "native-partial" {
		t.Fatalf("session_id evidence = %q", got)
	}
}

func TestHandleCommandKillSessionNoProcessFails(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "kill:session", State: adapter.CapabilitySupported}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	fakeSessionHomes(t, t.TempDir())
	killed := fakeProcessTable(t, nil)
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-session-none",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "missing-session",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_FAILED {
		t.Fatalf("status = %v (%s), want FAILED", result.Status, result.Reason)
	}
	if len(*killed) != 0 {
		t.Fatalf("未匹配到会话时不得终止进程：killed=%v", *killed)
	}
}

func TestHandleCommandKillAgentForeignTargetFails(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	killed := fakeProcessTable(t, []platform.Process{proc(77001, 1, "codex")})
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-agent-foreign",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT,
		TargetId:          "another-installation",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_FAILED {
		t.Fatalf("status = %v (%s), want FAILED", result.Status, result.Reason)
	}
	if len(*killed) != 0 {
		t.Fatalf("非本机 Agent 目标不得终止进程：killed=%v", *killed)
	}
}

func TestHandleCommandKillAgentTargetsManagedProcesses(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	killed := fakeProcessTable(t, []platform.Process{
		proc(77002, 1, "codex"),
		proc(77003, 1, "vim"),
	})
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-agent-own",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT,
		TargetId:          "inst-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("status = %v (%s), want SUCCEEDED", result.Status, result.Reason)
	}
	if !reflect.DeepEqual(*killed, []int{77002}) {
		t.Fatalf("killed = %v, want [77002]", *killed)
	}
	if result.Evidence == nil || result.Evidence.SubjectType != "agent" || result.Evidence.SubjectId != "inst-1" {
		t.Fatalf("evidence = %+v, want agent/inst-1", result.Evidence)
	}
}

func TestHandleCommandKillAgentWithoutMatcherIsUnsupported(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	killed := fakeProcessTable(t, []platform.Process{proc(77004, 1, "openclaw")})
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-agent-openclaw",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT,
		TargetId:          "inst-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "openclaw"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, "openclaw") {
		t.Fatalf("unsupported_reason = %q, want product id", result.UnsupportedReason)
	}
	if len(*killed) != 0 {
		t.Fatalf("无 matcher 时不得终止进程：killed=%v", *killed)
	}
}
