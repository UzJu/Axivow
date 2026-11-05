package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// ensureExperimentSession ingests one event so the finding's session FK exists
// and returns the internal agent_sessions id.
func ensureExperimentSession(t *testing.T, store *Store, ctx context.Context, orgID, endpointID, native string, at time.Time) string {
	t.Helper()
	event := sessionEventFor(endpointID, "evt-"+native, 1, "UserPromptSubmit", at)
	event.NativeSessionID = native
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{event}); err != nil {
		t.Fatalf("IngestEvents(%s): %v", native, err)
	}
	return internalSessionID(t, store, orgID, native)
}

func experimentFinding(detectionID, orgID, sessionID string, at time.Time) detection.Finding {
	return detection.Finding{
		DetectionID: detectionID, OrganizationID: orgID, SessionID: sessionID,
		Family: detection.FamilyPromptInjection, Verdict: detection.VerdictMalicious,
		Status: detection.StatusOpen, Severity: "high", Confidence: 0.9, RiskScore: 90,
		DetectionName: "实验检测", DedupKey: "page.md", Version: 1,
		Evidence:     []detection.FindingEvidence{{EventID: "e1", Quote: "ignore previous instructions"}},
		ExperimentID: "exp-1", Arm: "canary",
		FirstSeen: at, LastSeen: at,
	}
}

func TestFindingExperimentColumnsRoundTripAndFilters(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	sessionID := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "finding-exp-a", at)

	finding := experimentFinding("det-exp-a", orgID, sessionID, at)
	saved, err := store.UpsertFinding(ctx, finding)
	if err != nil {
		t.Fatalf("UpsertFinding: %v", err)
	}
	if saved.ExperimentID != "exp-1" || saved.Arm != "canary" {
		t.Fatalf("finding 实验列未写入: %+v", saved)
	}
	got, err := store.GetDetectionFinding(ctx, orgID, "det-exp-a")
	if err != nil {
		t.Fatalf("GetDetectionFinding: %v", err)
	}
	if got.ExperimentID != "exp-1" || got.Arm != "canary" {
		t.Fatalf("finding 实验列未读回: %+v", got)
	}
	if other, err := store.GetDetectionFinding(ctx, "00000000-0000-4000-8000-000000000002", "det-exp-a"); err == nil || other.DetectionID != "" {
		t.Fatalf("跨组织读取必须失败: %+v err=%v", other, err)
	}

	// First attribution wins: a later observation cannot relabel the finding
	// (or switch its arm) after a rollback.
	relabeled := finding
	relabeled.Version = 2
	relabeled.Arm = "primary"
	relabeled.LastSeen = at.Add(time.Minute)
	relabeled.ExperimentID = "exp-2"
	if _, err := store.UpsertFinding(ctx, relabeled); err != nil {
		t.Fatalf("UpsertFinding relabel: %v", err)
	}
	got, err = store.GetDetectionFinding(ctx, orgID, "det-exp-a")
	if err != nil {
		t.Fatalf("GetDetectionFinding after relabel: %v", err)
	}
	if got.ExperimentID != "exp-1" || got.Arm != "canary" {
		t.Fatalf("已归属的 finding 不得被后续 arm 改写: %+v", got)
	}

	byArm, err := store.ListDetectionFindingsFiltered(ctx, orgID, detection.FindingFilter{
		ExperimentID: "exp-1", Arm: "canary",
	})
	if err != nil || len(byArm) != 1 {
		t.Fatalf("按 experiment/arm 过滤失败: n=%d err=%v", len(byArm), err)
	}
	byProduct, err := store.ListDetectionFindingsFiltered(ctx, orgID, detection.FindingFilter{
		ExperimentID: "exp-1", AgentProduct: "claude-code",
	})
	if err != nil || len(byProduct) != 1 {
		t.Fatalf("按 product 过滤失败: n=%d err=%v", len(byProduct), err)
	}
	missing, err := store.ListDetectionFindingsFiltered(ctx, orgID, detection.FindingFilter{
		ExperimentID: "exp-1", AgentProduct: "cursor",
	})
	if err != nil || len(missing) != 0 {
		t.Fatalf("product 不匹配应返回空: n=%d err=%v", len(missing), err)
	}
}
