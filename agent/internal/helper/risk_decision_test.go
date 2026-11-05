package helper

import (
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func readDecisionRecord(t *testing.T, spool string) *runtime.EventRecord {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range records {
		if records[i].NativeEventName == "AxivowPolicyDecision" {
			return &records[i]
		}
	}
	return nil
}

func hasCoverageGap(t *testing.T, spool, reason string) bool {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range records {
		if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == reason {
			return true
		}
	}
	return false
}

// Hermes 的 stdout block 只能表明“已写出”，不能被记成 enforced/not_applied。
func TestRecordSessionRiskDecisionHermesUsesEmittedDeny(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := []byte(`{"hook_event_name":"pre_tool_call","session_id":"sess-hermes-1","tool_name":"terminal"}`)
	recordSessionRiskDecision(Options{SpoolPath: spool}, "hermes", payload, runtime.PolicyBundle{Version: "p-1"}, "i", "alert-1")
	decision := readDecisionRecord(t, spool)
	if decision == nil {
		t.Fatal("缺少策略决策事件")
	}
	if decision.Fields["action"] != "denied" || decision.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("Hermes 决策标签 = %+v", decision.Fields)
	}
	if decision.NativeSessionID != "sess-hermes-1" || decision.SessionSource != "session_id" {
		t.Fatalf("Hermes 会话 = (%q, %q)", decision.NativeSessionID, decision.SessionSource)
	}
}

// 同步研判没有 alert_id 时必须显式记录空 alert_id + no_alert_reason，并写
// 覆盖缺口，不能静默丢弃执行结果。
func TestRecordContextualDecisionWithoutAlertIDIsExplicit(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := []byte(`{"clineVersion":"4.1.26","hookName":"PreToolUse","taskId":"task-cline-9","workspaceRoots":["/w"]}`)
	recordContextualDecision(Options{SpoolPath: spool}, "cline", payload, runtime.PolicyBundle{Version: "p-1"},
		"i", "", "judgment-9", "block", "runtime-effective-1", false, "credential theft")
	decision := readDecisionRecord(t, spool)
	if decision == nil {
		t.Fatal("alert_id 为空时也必须记录执行结果")
	}
	if decision.Fields["alert_id"] != "" {
		t.Fatalf("alert_id = %v，期望显式空串", decision.Fields["alert_id"])
	}
	if decision.Fields["no_alert_reason"] != noAlertReasonSyncJudgment {
		t.Fatalf("no_alert_reason = %v", decision.Fields["no_alert_reason"])
	}
	if decision.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("Cline 决策标签 = %+v", decision.Fields)
	}
	if decision.NativeSessionID != "task-cline-9" || decision.SessionSource != "taskId" {
		t.Fatalf("Cline 会话 = (%q, %q)", decision.NativeSessionID, decision.SessionSource)
	}
	if !hasCoverageGap(t, spool, noAlertReasonSyncJudgment) {
		t.Fatal("缺少 sync_judgment_without_alert 覆盖缺口")
	}
}

// OpenClaw 的会话 ID 在 ctx.sessionId，SessionSource 必须反映真实来源。
func TestRecordContextualDecisionUsesNestedSessionSource(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := []byte(`{"schema":"axivow.openclaw.bridge/v1","event_name":"before_tool_call",
		"event":{"toolName":"read","runId":"run-1"},"ctx":{"sessionId":"sess-openclaw-2"}}`)
	recordContextualDecision(Options{SpoolPath: spool}, "openclaw", payload, runtime.PolicyBundle{Version: "p-1"},
		"i", "alert-2", "judgment-2", "block", "runtime-effective-1", false, "credential theft")
	decision := readDecisionRecord(t, spool)
	if decision == nil {
		t.Fatal("缺少策略决策事件")
	}
	if decision.Fields["alert_id"] != "alert-2" {
		t.Fatalf("alert_id = %v", decision.Fields["alert_id"])
	}
	if decision.NativeSessionID != "sess-openclaw-2" || decision.SessionSource != "ctx.sessionId" {
		t.Fatalf("OpenClaw 会话 = (%q, %q)", decision.NativeSessionID, decision.SessionSource)
	}
}
