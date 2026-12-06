package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func TestSessionJudgmentTokensSinceFiltersByWindow(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d1"
	bootstrapOrg(ctx, t, store, orgID, "org-budget-window", "admin")

	now := time.Now().UTC()
	sessionID := "00000000-0000-4000-8000-0000000000d2"
	old := judgment.Judgment{
		OrganizationID: orgID, EventID: "old", SessionID: sessionID,
		TriggerKind: judgment.TriggerSessionEvent, Status: judgment.StatusSucceeded,
		Verdict: judgment.VerdictBenign, InputTokens: 500, OutputTokens: 100,
		CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour),
	}
	recent := old
	recent.EventID = "recent"
	recent.InputTokens, recent.OutputTokens = 300, 50
	recent.CreatedAt = now.Add(-5 * time.Minute)
	recent.UpdatedAt = recent.CreatedAt
	if _, err := store.SaveDirect(ctx, old); err != nil {
		t.Fatalf("SaveDirect old: %v", err)
	}
	if _, err := store.SaveDirect(ctx, recent); err != nil {
		t.Fatalf("SaveDirect recent: %v", err)
	}

	used, err := store.SessionJudgmentTokensSince(ctx, orgID, sessionID, now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("SessionJudgmentTokensSince: %v", err)
	}
	if used != 350 {
		t.Fatalf("used = %d，期望 350（只统计窗口内）", used)
	}
}

func TestJudgmentStatusSummarySeparatesBudgetSkips(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000f1"
	bootstrapOrg(ctx, t, store, orgID, "org-status-summary", "admin")

	now := time.Now().UTC()
	items := []judgment.Judgment{
		{OrganizationID: orgID, EventID: "s1", Status: judgment.StatusSucceeded, Verdict: judgment.VerdictBenign, CreatedAt: now.Add(-time.Minute)},
		{OrganizationID: orgID, EventID: "s2", Status: judgment.StatusFailed, Verdict: judgment.VerdictUndetermined, ErrorCode: "semantic_detection_failed", CreatedAt: now.Add(-2 * time.Minute)},
		{OrganizationID: orgID, EventID: "s3", Status: judgment.StatusSkipped, Verdict: judgment.VerdictUndetermined, ErrorCode: "session_token_budget", CreatedAt: now.Add(-3 * time.Minute)},
		{OrganizationID: orgID, EventID: "s4", Status: judgment.StatusSkipped, Verdict: judgment.VerdictUndetermined, ErrorCode: "risk_gate_skipped", CreatedAt: now.Add(-4 * time.Minute)},
		{OrganizationID: orgID, EventID: "s5", Status: judgment.StatusSucceeded, Verdict: judgment.VerdictBenign, CreatedAt: now.Add(-2 * time.Hour)},
	}
	for i := range items {
		items[i].UpdatedAt = items[i].CreatedAt
		if _, err := store.SaveDirect(ctx, items[i]); err != nil {
			t.Fatalf("SaveDirect %s: %v", items[i].EventID, err)
		}
	}

	got, err := store.JudgmentStatusSummary(ctx, orgID, now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("JudgmentStatusSummary: %v", err)
	}
	if got.Total != 4 || got.Succeeded != 1 || got.Failed != 1 || got.BudgetPaused != 1 || got.SkippedOther != 1 {
		t.Fatalf("summary = %+v", got)
	}
	if got.LatestAt == nil {
		t.Fatal("latest_at 不应为空")
	}
}
