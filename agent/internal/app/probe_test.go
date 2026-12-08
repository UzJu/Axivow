package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func newTestAssoc(t *testing.T) (*probeSessionAssoc, string) {
	t.Helper()
	dir := t.TempDir()
	return &probeSessionAssoc{dirs: []string{dir}, refreshAfter: time.Minute}, dir
}

func coverageState(t *testing.T, event *agentv1.RuntimeEvent, path string) agentv1.FieldCoverageState {
	t.Helper()
	for _, item := range event.FieldCoverage {
		if item.FieldPath == path {
			return item.State
		}
	}
	return agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNSPECIFIED
}

func coverageReason(event *agentv1.RuntimeEvent, path string) string {
	for _, item := range event.FieldCoverage {
		if item.FieldPath == path {
			return item.Reason
		}
	}
	return ""
}

func TestEvidenceToProtoProcessFieldsAndCoverage(t *testing.T) {
	assoc, dir := newTestAssoc(t)
	pid := 4242
	if err := agentruntime.RecordSessionPID(filepath.Join(dir, "events.jsonl"), "sess-1",
		agentruntime.ProductClaudeCode, pid, agentruntime.PIDKindClient); err != nil {
		t.Fatalf("写入 session 记录失败: %v", err)
	}

	started := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	app := &App{}
	event := app.evidenceToProto(platform.Evidence{
		Kind:       platform.EvidenceKindProcess,
		OSUserID:   "501",
		ObservedAt: time.Now().UTC(),
		Process: &platform.Process{
			PID:        pid,
			PPID:       1,
			Name:       "claude",
			Executable: "/usr/local/bin/claude",
			Cmdline:    "claude --resume",
			Argv:       []string{"claude", "--resume"},
			StartTime:  &started,
		},
	}, assoc)
	if event == nil {
		t.Fatal("evidenceToProto 返回 nil")
	}
	if event.OsUserId != "501" {
		t.Errorf("os_user_id = %q，期望 501", event.OsUserId)
	}
	fields := event.NormalizedFields.AsMap()
	if fields["cmdline"] != "claude --resume" || fields["start_time"] != started.Format(time.RFC3339Nano) {
		t.Errorf("进程字段缺失: %+v", fields)
	}
	if argv, ok := fields["argv"].([]any); !ok || len(argv) != 2 || argv[1] != "--resume" {
		t.Errorf("argv 字段异常: %#v", fields["argv"])
	}
	if event.SessionId != "sess-1" || event.SessionIdSource != "synthetic" {
		t.Errorf("会话弱关联失败: session=%q source=%q", event.SessionId, event.SessionIdSource)
	}
	if event.AgentProduct != agentruntime.ProductClaudeCode {
		t.Errorf("弱关联应继承会话产品 %q，实际 %q", agentruntime.ProductClaudeCode, event.AgentProduct)
	}
	if got := coverageState(t, event, "session_id"); got != agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_OBSERVED {
		t.Errorf("session_id coverage = %v", got)
	}
	if got := coverageState(t, event, "native_tool_id"); got != agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_COLLECTED {
		t.Errorf("native_tool_id coverage = %v", got)
	}
	if got := coverageState(t, event, "os_user_id"); got != agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNSPECIFIED {
		t.Errorf("已观测的 os_user_id 不应出现覆盖缺口，实际 %v", got)
	}
}

func TestEvidenceToProtoAmbiguousSessionNotGuessed(t *testing.T) {
	assoc, dir := newTestAssoc(t)
	pid := 5151
	for _, session := range []string{"sess-a", "sess-b"} {
		if err := agentruntime.RecordSessionPID(filepath.Join(dir, "events.jsonl"), session,
			agentruntime.ProductClaudeCode, pid, agentruntime.PIDKindClient); err != nil {
			t.Fatalf("写入 session 记录失败: %v", err)
		}
	}
	event := (&App{}).evidenceToProto(platform.Evidence{
		Kind:       platform.EvidenceKindSocket,
		OSUserID:   "501",
		ObservedAt: time.Now().UTC(),
		Socket:     &platform.Socket{Protocol: "tcp", LocalAddr: "127.0.0.1:1234", PID: pid},
	}, assoc)
	if event.SessionId != "" {
		t.Errorf("多会话匹配时不得猜测 session_id，实际 %q", event.SessionId)
	}
	if got := coverageState(t, event, "session_id"); got != agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN {
		t.Errorf("session_id coverage = %v，期望 unknown", got)
	}
	if !strings.Contains(coverageReason(event, "session_id"), "多个会话") {
		t.Errorf("缺失歧义原因: %q", coverageReason(event, "session_id"))
	}
}

func TestEvidenceToProtoFileEventWithoutPID(t *testing.T) {
	assoc, _ := newTestAssoc(t)
	event := (&App{}).evidenceToProto(platform.Evidence{
		Kind:       platform.EvidenceKindFile,
		ObservedAt: time.Now().UTC(),
		File: &platform.FileEvent{
			PathHash:  "sha256:abc",
			Operation: platform.FileAccess,
			WatchMode: "inotify",
			Coverage: []platform.FieldCoverage{
				{Path: "file.pid", State: platform.CoverageNotCollected, Reason: "inotify 不报告触发进程"},
			},
		},
	}, assoc)
	if event == nil {
		t.Fatal("evidenceToProto 返回 nil")
	}
	fields := event.NormalizedFields.AsMap()
	if fields["watch_mode"] != "inotify" || fields["operation"] != "access" {
		t.Errorf("文件字段异常: %+v", fields)
	}
	if event.OsUserId != "" {
		t.Errorf("文件事件无法确定 OS 用户，不得用 Agent 用户代替: %q", event.OsUserId)
	}
	if got := coverageState(t, event, "pid"); got != agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN {
		t.Errorf("pid coverage = %v", got)
	}
	if got := coverageState(t, event, "os_user_id"); got != agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN {
		t.Errorf("os_user_id coverage = %v", got)
	}
	if got := coverageState(t, event, "session_id"); got != agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN {
		t.Errorf("session_id coverage = %v", got)
	}
	if event.SessionId != "" {
		t.Errorf("无 PID 时不得关联会话，实际 %q", event.SessionId)
	}
}

func TestEvidenceToProtoScrubsCmdlineSecrets(t *testing.T) {
	event := (&App{}).evidenceToProto(platform.Evidence{
		Kind:       platform.EvidenceKindProcess,
		OSUserID:   "501",
		ObservedAt: time.Now().UTC(),
		Process: &platform.Process{
			PID:     1234,
			Name:    "claude",
			Cmdline: "claude --token AKIAIOSFODNN7EXAMPLE",
		},
	}, nil)
	if event == nil {
		t.Fatal("evidenceToProto 返回 nil")
	}
	fields := event.NormalizedFields.AsMap()
	cmdline, _ := fields["cmdline"].(string)
	if strings.Contains(cmdline, "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("命令行中的凭证未脱敏: %q", cmdline)
	}
	if !strings.Contains(cmdline, "[已脱敏:") {
		t.Errorf("未看到脱敏占位符: %q", cmdline)
	}
}

func TestEvidenceToProtoCoverageReport(t *testing.T) {
	event := (&App{}).evidenceToProto(platform.Evidence{
		Kind:       platform.EvidenceKindCoverage,
		ObservedAt: time.Now().UTC(),
		Coverage: &platform.CoverageReport{
			Subject: "file",
			Fields: []platform.FieldCoverage{
				{Path: "file.events", State: platform.CoverageNotObserved, Reason: "inotify 队列溢出"},
			},
		},
	}, nil)
	if event == nil {
		t.Fatal("evidenceToProto 返回 nil")
	}
	fields := event.NormalizedFields.AsMap()
	if fields["subject"] != "file" {
		t.Errorf("coverage subject = %v", fields["subject"])
	}
	if got := coverageState(t, event, "file.events"); got != agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_OBSERVED {
		t.Errorf("file.events coverage = %v", got)
	}
	if event.SessionId != "" || event.OsUserId != "" {
		t.Errorf("coverage 事件不应伪造会话/OS 用户: %+v", event)
	}
}
