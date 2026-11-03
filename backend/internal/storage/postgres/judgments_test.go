package postgres

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func TestIngestEnqueuesJudgmentForTargetEvent(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	fields, _ := json.Marshal(map[string]any{
		"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"},
	})
	target := runtime.Event{
		InstallationID: "inst-alerts", EndpointID: endpoint.ID, EventID: "target-1", Sequence: 1,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: "PreToolUse",
		NormalizedJSON: fields, ObservedAt: at, NativeSessionID: "sess-alerts",
		OSUserID: "501", AgentInstanceID: "claude-alerts", SessionIDSource: "native",
	}
	decision := decisionEventFor(endpoint.ID, "decision-1", 2, "would_block", "rule-1", at, "target-1")
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{target, decision}); err != nil || n != 2 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	job, err := store.ClaimJob(ctx)
	if err != nil {
		t.Fatalf("ClaimJob: %v", err)
	}
	if job.EventID != "target-1" || job.AlertID == "" || job.SessionID == "" {
		t.Fatalf("job = %+v", job)
	}
	if job.TriggerKind != judgment.TriggerPolicyDecision {
		t.Fatalf("trigger = %q", job.TriggerKind)
	}

	item := judgment.Judgment{
		OrganizationID: orgID, AlertID: job.AlertID, EventID: job.EventID, SessionID: job.SessionID,
		EndpointID: endpoint.ID, RuleID: "rule-1", ControlPoint: "PreToolUse",
		Status: judgment.StatusSucceeded, Verdict: judgment.VerdictSuspicious,
		RiskScore: 55, Confidence: 0.8, Categories: []string{"command"},
		Evidence:  []judgment.Evidence{{EventID: "target-1", Quote: "echo hi"}},
		Rationale: "test", PromptVersion: judgment.PromptVersion, ContextVersion: judgment.ContextVersion,
		TriggerKind: judgment.TriggerPolicyDecision, CreatedAt: at, UpdatedAt: at,
	}
	if err := store.SaveJudgment(ctx, job, item); err != nil {
		t.Fatalf("SaveJudgment: %v", err)
	}
	list, err := store.ListByAlert(ctx, orgID, job.AlertID, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListByAlert len=%d err=%v", len(list), err)
	}
	if list[0].Verdict != judgment.VerdictSuspicious || list[0].RiskScore != 55 {
		t.Fatalf("stored judgment = %+v", list[0])
	}
}
