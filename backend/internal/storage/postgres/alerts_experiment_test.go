package postgres

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func experimentAlert(orgID, dedupKey, experimentID, arm string, at time.Time) runtime.Alert {
	return runtime.Alert{
		OrganizationID: orgID, DedupKey: dedupKey, ProtectionID: "runtime.ai-context",
		Severity: "high", Category: "ai.context", ControlPoint: "PreToolUse",
		DecisionAction: "would_block", Status: runtime.AlertOpen,
		FirstSeen: at, LastSeen: at, Count: 1,
		EvidenceEventIDs: []string{"e1"},
		Scope: runtime.AlertScope{
			EndpointID: "endpoint-alert-exp", SessionID: "native-alert-exp",
			RuntimeSessionID: "runtime-alert-exp", AgentProduct: "claude-code",
		},
		ExperimentID: experimentID, Arm: arm,
	}
}

func TestAlertExperimentAttributionAndDedupSeparation(t *testing.T) {
	store, ctx, orgID, _ := alertTestSetup(t)
	at := time.Date(2026, 11, 5, 2, 0, 0, 0, time.UTC)

	nonExperiment, err := store.UpsertAlert(ctx, orgID, experimentAlert(orgID, "shared|dedup", "", "", at))
	if err != nil {
		t.Fatalf("UpsertAlert non-experiment: %v", err)
	}
	if nonExperiment.ExperimentID != "" || nonExperiment.Arm != "" {
		t.Fatalf("非实验告警应为空归属: %+v", nonExperiment)
	}

	experiment, err := store.UpsertAlert(ctx, orgID, experimentAlert(
		orgID, "shared|dedup|exp:exp-1|arm:primary", "exp-1", "primary", at))
	if err != nil {
		t.Fatalf("UpsertAlert experiment: %v", err)
	}
	if experiment.ID == nonExperiment.ID {
		t.Fatalf("实验告警不得与非实验告警合并: %s", experiment.ID)
	}
	got, err := store.GetAlert(ctx, orgID, experiment.ID)
	if err != nil {
		t.Fatalf("GetAlert experiment: %v", err)
	}
	if got.ExperimentID != "exp-1" || got.Arm != "primary" {
		t.Fatalf("告警实验列未读回: %+v", got)
	}

	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{ExperimentID: "exp-1", Arm: "primary"})
	if err != nil || page.Total != 1 {
		t.Fatalf("按 experiment/arm 过滤失败: total=%d err=%v", page.Total, err)
	}
	byProduct, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{AgentProduct: "claude-code"})
	if err != nil || byProduct.Total != 2 {
		t.Fatalf("按 product 过滤失败: total=%d err=%v", byProduct.Total, err)
	}
	otherProduct, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{AgentProduct: "cursor"})
	if err != nil || otherProduct.Total != 0 {
		t.Fatalf("product 不匹配应返回空: total=%d err=%v", otherProduct.Total, err)
	}
}
