package postgres

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func selfProtectionEvent(action, ruleID, target string) runtime.Event {
	normalized, _ := json.Marshal(map[string]any{
		"action":           action,
		"rule_id":          ruleID,
		"policy_version":   "policy-7",
		"control_point":    "PreToolUse",
		"reason":           "attempted to modify or remove Axivow Security files, plugin, or service",
		"execution_status": "enforced",
		"target_event_id":  target,
	})
	return runtime.Event{
		InstallationID:  "inst-self",
		EndpointID:      "endpoint-1",
		EventID:         "decision-event-1",
		AgentProduct:    "claude-code",
		Surface:         "cli",
		NativeEventName: decisionEventName,
		NormalizedJSON:  normalized,
		ObservedAt:      time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		NativeSessionID: "native-session-1",
		OSUserID:        "501",
		AgentInstanceID: "claude-self",
		SessionIDSource: "native",
	}
}

func TestSelfProtectionAlertFromDecision(t *testing.T) {
	cases := []struct {
		name      string
		event     runtime.Event
		sessionID string
		wantOK    bool
		wantSever string
	}{
		{"denied-is-high", selfProtectionEvent("denied", "self-protection", "target-1"), "session-uuid", true, "high"},
		{"would-block-is-medium", selfProtectionEvent("would_block", "self-protection", "target-1"), "session-uuid", true, "medium"},
		{"other-rule-is-ignored", selfProtectionEvent("denied", "rule-other", "target-1"), "session-uuid", false, ""},
		{"detected-is-ignored", selfProtectionEvent("detected", "self-protection", "target-1"), "session-uuid", false, ""},
		{"allow-is-ignored", selfProtectionEvent("allowed", "self-protection", "target-1"), "session-uuid", false, ""},
		{"non-decision-event-is-ignored", func() runtime.Event {
			e := selfProtectionEvent("denied", "self-protection", "target-1")
			e.NativeEventName = "PreToolUse"
			return e
		}(), "session-uuid", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			alert, ok := selfProtectionAlert("org-1", tc.event, tc.sessionID)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if alert.Severity != tc.wantSever {
				t.Fatalf("severity = %q, want %q", alert.Severity, tc.wantSever)
			}
			if alert.ProtectionID != runtime.SelfProtectionProtectionID {
				t.Fatalf("protection_id = %q", alert.ProtectionID)
			}
			if alert.Category != "policy_bypass" {
				t.Fatalf("category = %q", alert.Category)
			}
			if alert.Scope.EndpointID != "endpoint-1" || alert.Scope.SessionID != "native-session-1" ||
				alert.Scope.RuntimeSessionID != tc.sessionID || alert.Scope.AgentProduct != "claude-code" {
				t.Fatalf("scope = %+v", alert.Scope)
			}
			if alert.EffectStatus != "enforced" || alert.PolicyVersion != "policy-7" ||
				alert.ControlPoint != "PreToolUse" {
				t.Fatalf("decision fields lost: %+v", alert)
			}
			if len(alert.EvidenceEventIDs) != 2 || alert.EvidenceEventIDs[0] != "target-1" ||
				alert.EvidenceEventIDs[1] != "decision-event-1" {
				t.Fatalf("evidence = %v", alert.EvidenceEventIDs)
			}
		})
	}
}

func TestSelfProtectionAlertDedupScopesPerSession(t *testing.T) {
	event := selfProtectionEvent("denied", "self-protection", "target-1")
	first, ok := selfProtectionAlert("org-1", event, "session-a")
	if !ok {
		t.Fatal("expected alert")
	}
	second, ok := selfProtectionAlert("org-1", event, "session-b")
	if !ok {
		t.Fatal("expected alert")
	}
	if first.DedupKey == second.DedupKey {
		t.Fatalf("不同会话不应合并到同一告警: %q", first.DedupKey)
	}

	noSession := selfProtectionEvent("denied", "self-protection", "")
	fallback, ok := selfProtectionAlert("org-1", noSession, "")
	if !ok {
		t.Fatal("expected alert")
	}
	if fallback.DedupKey != "self-protection|v1|endpoint-1|native:native-session-1" {
		t.Fatalf("无内部会话时应按原生会话去重: %q", fallback.DedupKey)
	}
}

// TestSelfProtectionAlertIngestAggregates verifies the ingest wiring: repeated
// self-protection denials in one session update one active alert and append one
// immutable detection instance per attempt.
func TestSelfProtectionAlertIngestAggregates(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		decisionEventFor(endpoint.ID, "sp-1", 1, "denied", "self-protection", t0, "sp-target-1"),
		decisionEventFor(endpoint.ID, "sp-2", 2, "would_block", "self-protection", t0.Add(time.Minute), "sp-target-2"),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != 2 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}

	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{
		ProtectionID: runtime.SelfProtectionProtectionID,
	})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("自保护告警应聚合为 1 条，实际 %d: %+v", len(page.Items), page.Items)
	}
	alert := page.Items[0]
	if alert.Count != 2 || alert.Severity != "high" {
		t.Fatalf("count=%d severity=%q，期望 2/high", alert.Count, alert.Severity)
	}
	if alert.Category != "policy_bypass" || alert.DecisionAction != "denied" {
		t.Fatalf("category=%q decision=%q，期望保留更强的 denied", alert.Category, alert.DecisionAction)
	}
	if alert.Scope.EndpointID != endpoint.ID || alert.Scope.RuntimeSessionID == "" {
		t.Fatalf("scope = %+v", alert.Scope)
	}
	detections, err := store.ListAlertDetections(ctx, orgID, alert.ID, 10)
	if err != nil {
		t.Fatalf("ListAlertDetections: %v", err)
	}
	if len(detections) != 2 {
		t.Fatalf("检测实例 = %d，期望 2", len(detections))
	}

	// A non-self-protection rule must not create a second alert.
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		decisionEventFor(endpoint.ID, "sp-3", 3, "denied", "rule-1", t0.Add(2*time.Minute), "sp-target-3"),
	}); err != nil {
		t.Fatalf("IngestEvents rule-1: %v", err)
	}
	page, err = store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("普通规则不应创建告警: len=%d err=%v", len(page.Items), err)
	}
}
