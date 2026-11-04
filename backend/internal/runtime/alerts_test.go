package runtime

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func decisionEvent(t *testing.T, action string, normalized map[string]any) Event {
	t.Helper()
	raw, err := json.Marshal(normalized)
	if err != nil {
		t.Fatalf("marshal normalized: %v", err)
	}
	return Event{
		EndpointID:      "ep-1",
		EventID:         "event-a",
		NativeEventName: "AxivowPolicyDecision",
		NormalizedJSON:  raw,
		ObservedAt:      time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		NativeSessionID: "s-1",
		AgentProduct:    "claude-code",
		AgentInstanceID: "claude-a",
		OSUserID:        "501",
	}
}

func TestAlertFromEventActionMapping(t *testing.T) {
	cases := []struct {
		action   string
		severity string
		want     bool
	}{
		{action: "denied", severity: "high", want: true},
		{action: "redacted", severity: "medium", want: true},
		{action: "would_block", severity: "low", want: true},
		{action: "would_redact", severity: "low", want: true},
		{action: "detected", want: false},
		{action: "unknown", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			event := decisionEvent(t, tc.action, map[string]any{
				"action":           tc.action,
				"rule_id":          "rule-1",
				"policy_version":   "p-1",
				"model_version":    "m-1",
				"execution_status": "enforced",
				"target_event_id":  "target-1",
			})
			alert, ok := AlertFromEvent("org-1", event, "runtime-session-1")
			if ok != tc.want {
				t.Fatalf("ok = %v, want %v", ok, tc.want)
			}
			if !ok {
				return
			}
			if alert.Severity != tc.severity {
				t.Fatalf("severity = %q, want %q", alert.Severity, tc.severity)
			}
			if alert.DedupKey != "ep-1|s-1|rule-1|" {
				t.Fatalf("dedup_key = %q", alert.DedupKey)
			}
			if alert.ProtectionID != "rule-1" {
				t.Fatalf("protection_id 应默认取 rule_id，实际 %q", alert.ProtectionID)
			}
			if alert.EffectStatus != "enforced" || alert.PolicyVersion != "p-1" || alert.ModelVersion != "m-1" {
				t.Fatalf("字段映射错误: %+v", alert)
			}
			if len(alert.EvidenceEventIDs) != 2 || alert.EvidenceEventIDs[0] != "event-a" || alert.EvidenceEventIDs[1] != "target-1" {
				t.Fatalf("evidence_event_ids = %v", alert.EvidenceEventIDs)
			}
			if alert.Scope.EndpointID != "ep-1" || alert.Scope.SessionID != "s-1" ||
				alert.Scope.RuntimeSessionID != "runtime-session-1" ||
				alert.Scope.AgentProduct != "claude-code" || alert.Scope.OSUserID != "501" {
				t.Fatalf("scope = %+v", alert.Scope)
			}
			if alert.Status != AlertOpen || alert.Count != 1 {
				t.Fatalf("初始状态错误: %+v", alert)
			}
		})
	}
}

func TestAlertFromEventPrefersExplicitProtectionAndSkipsNonDecisions(t *testing.T) {
	event := decisionEvent(t, "denied", map[string]any{
		"action": "denied", "rule_id": "rule-1", "protection_id": "protection-9",
	})
	alert, ok := AlertFromEvent("org-1", event, "")
	if !ok || alert.ProtectionID != "protection-9" {
		t.Fatalf("显式 protection_id 应优先: ok=%v alert=%+v", ok, alert)
	}
	// 同一事件 id 作为 target 时不重复写入证据。
	if len(alert.EvidenceEventIDs) != 1 {
		t.Fatalf("evidence_event_ids = %v", alert.EvidenceEventIDs)
	}

	other := event
	other.NativeEventName = "PreToolUse"
	if _, ok := AlertFromEvent("org-1", other, ""); ok {
		t.Fatal("非决策事件不应生成告警")
	}
	broken := event
	broken.NormalizedJSON = []byte("{not-json")
	if _, ok := AlertFromEvent("org-1", broken, ""); ok {
		t.Fatal("无法解析的决定不应生成告警")
	}
}

func TestAlertFromEventKeepsRuleContext(t *testing.T) {
	longEvidence := strings.Repeat("x", 400)
	event := decisionEvent(t, "would_block", map[string]any{
		"action":           "would_block",
		"rule_id":          "rt.command.recursive_delete",
		"policy_version":   "p-1",
		"execution_status": "not_applied",
		"control_point":    "PreToolUse",
		"reason":           "builtin rule matched in observe mode",
		"findings": []any{
			map[string]any{
				"rule_id":       "rt.command.recursive_delete",
				"category":      "command",
				"control_point": "PreToolUse",
				"severity":      "high",
				"mode":          "observe",
				"action":        "would_deny",
				"reason":        "recursive delete targets a path outside the workspace",
				"evidence": []any{
					"/tmp/axivow-alert-e2e (outside workspace)",
					longEvidence,
					"",
					"e-2", "e-3", "e-4", "e-5",
				},
			},
		},
	})
	alert, ok := AlertFromEvent("org-1", event, "")
	if !ok {
		t.Fatal("应生成告警")
	}
	if alert.Severity != "high" || alert.RuleSeverity != "high" {
		t.Fatalf("severity=%q rule_severity=%q，观察模式下的 high 规则不应降为 low", alert.Severity, alert.RuleSeverity)
	}
	if alert.DecisionAction != "would_block" || alert.RuleMode != "observe" {
		t.Fatalf("decision_action=%q rule_mode=%q", alert.DecisionAction, alert.RuleMode)
	}
	if alert.Category != "command" || alert.ControlPoint != "PreToolUse" {
		t.Fatalf("category=%q control_point=%q", alert.Category, alert.ControlPoint)
	}
	if alert.Reason != "recursive delete targets a path outside the workspace" {
		t.Fatalf("reason = %q", alert.Reason)
	}
	if len(alert.Evidence) != maxAlertEvidenceItems {
		t.Fatalf("evidence 条数 = %d，期望上限 %d", len(alert.Evidence), maxAlertEvidenceItems)
	}
	if len(alert.Evidence[1]) != maxAlertEvidenceBytes {
		t.Fatalf("evidence 未截断: %d", len(alert.Evidence[1]))
	}
}

func TestAlertFromEventFallsBackWithoutFindings(t *testing.T) {
	event := decisionEvent(t, "would_block", map[string]any{
		"action": "would_block", "rule_id": "rule-1",
	})
	alert, ok := AlertFromEvent("org-1", event, "")
	if !ok {
		t.Fatal("应生成告警")
	}
	if alert.Severity != "low" || alert.RuleSeverity != "" {
		t.Fatalf("无 finding 时应使用动作严重度，得到 %+v", alert)
	}
	if alert.Evidence == nil || len(alert.Evidence) != 0 {
		t.Fatalf("evidence 应为空数组: %+v", alert.Evidence)
	}
}

func TestValidAlertStatus(t *testing.T) {
	for _, status := range AlertStatuses {
		if !ValidAlertStatus(status) {
			t.Fatalf("%s 应为合法状态", status)
		}
	}
	for _, status := range []AlertStatus{"", "blocked", "OPEN"} {
		if ValidAlertStatus(status) {
			t.Fatalf("%q 不应为合法状态", status)
		}
	}
	if !IsActiveAlertStatus(AlertTriaged) || IsActiveAlertStatus(AlertResolved) {
		t.Fatal("活动状态集合错误")
	}
}

func TestAlertFromEventCarriesExecutionAlertID(t *testing.T) {
	event := decisionEvent(t, "denied", map[string]any{
		"action":           "denied",
		"alert_id":         "alert-ai-1",
		"rule_id":          "",
		"execution_status": "enforced",
		"control_point":    "UserPromptSubmit",
	})
	alert, ok := AlertFromEvent("org-1", event, "")
	if !ok {
		t.Fatal("execution decision should be recognized")
	}
	if alert.ExecutionAlertID != "alert-ai-1" {
		t.Fatalf("ExecutionAlertID = %q", alert.ExecutionAlertID)
	}
}
