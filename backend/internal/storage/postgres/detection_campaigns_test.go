package postgres

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func TestCampaignCorrelatesSameFamilyEntityAcrossSessions(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Now().UTC()
	eventA := sessionEventFor(endpoint.ID, "campaign-a", 1, "UserPromptSubmit", at)
	eventA.NativeSessionID = "campaign-a"
	eventB := sessionEventFor(endpoint.ID, "campaign-b", 1, "UserPromptSubmit", at.Add(time.Second))
	eventB.NativeSessionID = "campaign-b"
	events := []runtime.Event{eventA, eventB}
	if _, err := store.IngestEvents(ctx, orgID, events); err != nil {
		t.Fatal(err)
	}
	sessionA := internalSessionID(t, store, orgID, "campaign-a")
	sessionB := internalSessionID(t, store, orgID, "campaign-b")
	save := func(sessionID, detectionID string, seen time.Time) detection.Finding {
		finding := detection.Finding{
			DetectionID: detectionID, OrganizationID: orgID, SessionID: sessionID,
			Family: detection.FamilyPromptInjection, FamilyLabel: "提示注入",
			Verdict: detection.VerdictMalicious, Status: detection.StatusOpen, Severity: "high",
			Confidence: 0.9, RiskScore: 90, DetectionName: "注入测试",
			Evidence: []detection.FindingEvidence{{EventID: "e1", Quote: "ignore previous instructions"}},
			DedupKey: "page.md", Version: 1, FirstSeen: seen, LastSeen: seen,
		}
		if _, err := store.UpsertFinding(ctx, finding); err != nil {
			t.Fatal(err)
		}
		if err := store.UpsertCampaignForFinding(ctx, orgID, finding); err != nil {
			t.Fatal(err)
		}
		return finding
	}
	save(sessionA, "det-campaign-a", at)
	save(sessionB, "det-campaign-b", at.Add(time.Second))
	campaigns, err := store.ListCampaigns(ctx, orgID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(campaigns) != 1 || campaigns[0].SessionCount < 2 || campaigns[0].DedupKey != "page.md" {
		t.Fatalf("unexpected campaigns: %+v", campaigns)
	}
}
