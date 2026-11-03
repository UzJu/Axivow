package postgres

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func storedJudgmentCoverage(t *testing.T, store *Store, eventID string) map[string]any {
	t.Helper()
	var raw []byte
	if err := store.pool.QueryRow(t.Context(), `
SELECT context_coverage FROM runtime_judgments
WHERE organization_id = $1 AND event_id = $2`,
		"00000000-0000-4000-8000-000000000001", eventID).Scan(&raw); err != nil {
		t.Fatalf("读取 context_coverage: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("context_coverage 不是有效 JSON: %v", err)
	}
	return decoded
}

// TestJudgmentPersistsContextCoverage verifies both save paths store the
// bounded coverage JSON and that an absent coverage becomes an empty object.
func TestJudgmentPersistsContextCoverage(t *testing.T) {
	store, ctx, orgID, _ := alertTestSetup(t)
	t0 := time.Date(2026, 11, 2, 5, 0, 0, 0, time.UTC)

	direct := judgment.Judgment{
		OrganizationID: orgID, EventID: "coverage-direct", SessionID: "session-1",
		Status: judgment.StatusSucceeded, Verdict: judgment.VerdictBenign,
		TriggerKind: judgment.TriggerSessionEvent, PromptVersion: judgment.PromptVersion,
		ContextCoverage: json.RawMessage(`{"events_total":3,"events_selected":2,"summary_available":false,"summary_source":"none","missing_fields":["memory_keys"],"truncated_sections":["memory_recent"],"events_purged":false}`),
		CreatedAt:       t0, UpdatedAt: t0,
	}
	saved, err := store.SaveDirect(ctx, direct)
	if err != nil {
		t.Fatalf("SaveDirect: %v", err)
	}
	coverage := storedJudgmentCoverage(t, store, saved.EventID)
	if coverage["events_total"] != float64(3) || coverage["summary_available"] != false {
		t.Fatalf("SaveDirect coverage 未落库: %+v", coverage)
	}
	if sections, _ := coverage["truncated_sections"].([]any); len(sections) != 1 || sections[0] != "memory_recent" {
		t.Fatalf("SaveDirect 截断段未落库: %+v", coverage)
	}

	if err := store.Enqueue(ctx, orgID, "", "coverage-worker", "", judgment.TriggerSessionEvent, "", true); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	job, err := store.ClaimJob(ctx)
	if err != nil {
		t.Fatalf("ClaimJob: %v", err)
	}
	worker := judgment.Judgment{
		OrganizationID: orgID, EventID: job.EventID, SessionID: "session-1",
		Status: judgment.StatusSucceeded, Verdict: judgment.VerdictBenign,
		TriggerKind: job.TriggerKind, PromptVersion: judgment.PromptVersion,
		ContextCoverage: json.RawMessage(`{"events_total":9,"events_selected":4}`),
		CreatedAt:       t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute),
	}
	if err := store.SaveJudgment(ctx, job, worker); err != nil {
		t.Fatalf("SaveJudgment: %v", err)
	}
	coverage = storedJudgmentCoverage(t, store, "coverage-worker")
	if coverage["events_total"] != float64(9) || coverage["events_selected"] != float64(4) {
		t.Fatalf("SaveJudgment coverage 未落库: %+v", coverage)
	}

	empty := judgment.Judgment{
		OrganizationID: orgID, EventID: "coverage-empty", SessionID: "session-1",
		Status: judgment.StatusSucceeded, Verdict: judgment.VerdictBenign,
		TriggerKind: judgment.TriggerSessionEvent, PromptVersion: judgment.PromptVersion,
		CreatedAt: t0.Add(2 * time.Minute), UpdatedAt: t0.Add(2 * time.Minute),
	}
	if _, err := store.SaveDirect(ctx, empty); err != nil {
		t.Fatalf("SaveDirect empty: %v", err)
	}
	coverage = storedJudgmentCoverage(t, store, "coverage-empty")
	if len(coverage) != 0 {
		t.Fatalf("缺失 coverage 应写入空对象: %+v", coverage)
	}
}
