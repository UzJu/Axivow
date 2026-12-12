package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func insertRunningJob(t *testing.T, store *Store, orgID, eventID, sessionID string, trigger judgment.TriggerKind) judgment.Job {
	t.Helper()
	var id string
	var attempt int
	err := store.pool.QueryRow(context.Background(), `
INSERT INTO runtime_judgment_jobs
  (organization_id, event_id, session_id, trigger_kind, policy_version, shadow, status, attempt)
VALUES ($1, $2, $3, $4, '', false, 'running', 1)
RETURNING id::text, attempt`, orgID, eventID, sessionID, string(trigger)).Scan(&id, &attempt)
	if err != nil {
		t.Fatalf("insert job: %v", err)
	}
	return judgment.Job{
		ID: id, OrganizationID: orgID, EventID: eventID, SessionID: sessionID,
		TriggerKind: trigger, Attempt: attempt,
	}
}

// A repeated save that hits the judgment identity conflict must reuse the
// persisted conclusion: the alert count and detection history stay at one, and
// the session risk keeps the first result.
func TestSaveJudgmentRerunDoesNotDoubleCount(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		decisionEventFor(endpoint.ID, "d-rerun", 1, "denied", "rule-rerun", t0, "target-rerun"),
	}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	sessionID := internalSessionID(t, store, orgID, "sess-alerts")

	makeJudgment := func(verdict judgment.Verdict, score int, at time.Time) judgment.Judgment {
		return judgment.Judgment{
			OrganizationID: orgID, EventID: "judged-event", SessionID: sessionID,
			EndpointID: endpoint.ID, ControlPoint: "PreToolUse",
			Status: judgment.StatusSucceeded, Verdict: verdict,
			RiskScore: score, Confidence: 0.8, RecommendedAction: "review",
			DetectionName: "重复保存", Categories: []string{"tool_abuse"}, Rationale: "r",
			Evidence:    []judgment.Evidence{{EventID: "judged-event", Quote: "echo hi"}},
			TriggerKind: judgment.TriggerSessionEvent, PromptVersion: "p-1", ModelProfile: "profile-1",
			CreatedAt: at, UpdatedAt: at,
		}
	}
	first := insertRunningJob(t, store, orgID, "judged-event", sessionID, judgment.TriggerSessionEvent)
	if err := store.SaveJudgment(ctx, first, makeJudgment(judgment.VerdictSuspicious, 55, t0)); err != nil {
		t.Fatalf("first SaveJudgment: %v", err)
	}
	second := insertRunningJob(t, store, orgID, "judged-event", sessionID, judgment.TriggerPolicyDecision)
	if err := store.SaveJudgment(ctx, second, makeJudgment(judgment.VerdictMalicious, 90, t0.Add(time.Minute))); err != nil {
		t.Fatalf("second SaveJudgment: %v", err)
	}

	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("alerts total=%d err=%v", page.Total, err)
	}
	if page.Items[0].Count != 1 {
		t.Fatalf("alert count = %d, want 1 (no re-aggregation)", page.Items[0].Count)
	}
	var detections int
	if err := store.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM runtime_alert_detections WHERE organization_id = $1`, orgID).Scan(&detections); err != nil {
		t.Fatalf("count detections: %v", err)
	}
	if detections != 1 {
		t.Fatalf("detections = %d, want 1", detections)
	}
	session, err := store.GetAgentSession(ctx, orgID, sessionID)
	if err != nil {
		t.Fatalf("GetAgentSession: %v", err)
	}
	if session.RiskScore != 55 {
		t.Fatalf("session risk = %d, want the persisted conclusion 55", session.RiskScore)
	}
}
