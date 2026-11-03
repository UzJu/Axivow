package postgres

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func TestJudgmentStatsByRuleAggregatesStatuses(t *testing.T) {
	store, ctx, orgID, _ := alertTestSetup(t)
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	save := func(eventID, ruleID string, status judgment.Status, verdict judgment.Verdict, createdAt time.Time) {
		t.Helper()
		item := judgment.Judgment{
			OrganizationID: orgID, EventID: eventID, RuleID: ruleID,
			Status: status, Verdict: verdict, RiskScore: 50, Confidence: 0.7,
			TriggerKind: judgment.TriggerPolicyDecision, PromptVersion: judgment.PromptVersion,
			ModelProfile: "test", CreatedAt: createdAt, UpdatedAt: createdAt,
		}
		if _, err := store.SaveDirect(ctx, item); err != nil {
			t.Fatalf("SaveDirect(%s): %v", eventID, err)
		}
	}
	save("stats-1", "rule-1", judgment.StatusSucceeded, judgment.VerdictSuspicious, at)
	save("stats-2", "rule-1", judgment.StatusFailed, judgment.VerdictUndetermined, at.Add(time.Minute))
	save("stats-3", "rule-1", judgment.StatusUndetermined, judgment.VerdictUndetermined, at.Add(2*time.Minute))
	save("stats-4", "rule-2", judgment.StatusSkipped, judgment.VerdictUndetermined, at.Add(3*time.Minute))

	stats, err := store.JudgmentStatsByRule(ctx, orgID, []string{"rule-1", "rule-2"})
	if err != nil {
		t.Fatalf("JudgmentStatsByRule: %v", err)
	}
	first := stats["rule-1"]
	if first.Total != 3 || first.Succeeded != 1 || first.Failed != 1 || first.Undetermined != 1 {
		t.Fatalf("rule-1 stats = %+v", first)
	}
	if first.LastJudgedAt == nil || !first.LastJudgedAt.Equal(at.Add(2*time.Minute)) {
		t.Fatalf("rule-1 last_judged_at = %v", first.LastJudgedAt)
	}
	second := stats["rule-2"]
	if second.Total != 1 || second.Failed != 0 || second.Skipped != 1 {
		t.Fatalf("skipped_budget 必须单独计数: %+v", second)
	}
}
