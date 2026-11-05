package postgres

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func experimentJudgment(orgID, sessionID, eventID, experimentID, arm, projection string, at time.Time) judgment.Judgment {
	return judgment.Judgment{
		OrganizationID: orgID, EventID: eventID, SessionID: sessionID,
		Status: judgment.StatusSucceeded, Verdict: judgment.VerdictMalicious,
		RiskScore: 90, Confidence: 0.9, RecommendedAction: "block",
		TriggerKind: judgment.TriggerPolicyDecision, PromptVersion: judgment.PromptVersion,
		ModelProfile: "test", DetectionName: "实验研判",
		Categories:   []string{"prompt_injection"},
		Evidence:     []judgment.Evidence{{EventID: eventID, Quote: "ignore previous instructions"}},
		ExperimentID: experimentID, Arm: arm, AlertProjection: projection,
		CreatedAt: at, UpdatedAt: at,
	}
}

func TestJudgmentExperimentColumnsAndControlSuppression(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 5, 1, 0, 0, 0, time.UTC)
	event := sessionEventFor(endpoint.ID, "judgment-exp-1", 1, "PreToolUse", at)
	event.NativeSessionID = "judgment-exp"
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{event}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	sessionID := internalSessionID(t, store, orgID, "judgment-exp")

	canary := experimentJudgment(orgID, sessionID, "judgment-exp-1", "exp-1", "canary", "on", at)
	saved, err := store.SaveDirect(ctx, canary)
	if err != nil {
		t.Fatalf("SaveDirect canary: %v", err)
	}
	if saved.AlertID == "" {
		t.Fatalf("canary projection=on 应创建告警: %+v", saved)
	}
	got, err := store.Get(ctx, orgID, saved.ID)
	if err != nil {
		t.Fatalf("Get judgment: %v", err)
	}
	if got.ExperimentID != "exp-1" || got.Arm != "canary" {
		t.Fatalf("judgment 实验列未读回: %+v", got)
	}
	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{
		ExperimentID: "exp-1", Arm: "canary", AgentProduct: "claude-code",
	})
	if err != nil || page.Total != 1 {
		t.Fatalf("告警实验维度过滤失败: total=%d err=%v", page.Total, err)
	}
	if page.Items[0].ExperimentID != "exp-1" || page.Items[0].Arm != "canary" {
		t.Fatalf("告警实验列未读回: %+v", page.Items[0])
	}
	if other, err := store.Get(ctx, "00000000-0000-4000-8000-000000000002", saved.ID); err == nil || other.ID != "" {
		t.Fatalf("跨组织读取研判必须失败: %+v err=%v", other, err)
	}

	control := experimentJudgment(orgID, sessionID, "judgment-exp-2", "exp-1", "control_no_alert", "off", at.Add(time.Minute))
	savedControl, err := store.SaveDirect(ctx, control)
	if err != nil {
		t.Fatalf("SaveDirect control: %v", err)
	}
	if savedControl.AlertID != "" {
		t.Fatalf("control_no_alert 绝不允许创建告警: %+v", savedControl)
	}
	page, err = store.ListAlerts(ctx, orgID, runtime.AlertFilter{ExperimentID: "exp-1"})
	if err != nil || page.Total != 1 {
		t.Fatalf("control 不得新增实验告警: total=%d err=%v", page.Total, err)
	}
}
