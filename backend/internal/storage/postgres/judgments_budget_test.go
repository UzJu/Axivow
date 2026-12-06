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
