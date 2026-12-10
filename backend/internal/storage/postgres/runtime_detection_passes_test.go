package postgres

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// TestRecordDetectionPassPersistsCoverageGap verifies one pass row keeps the
// budget outcome, the truncation reasons and the coverage JSON without storing
// any evidence text.
func TestRecordDetectionPassPersistsCoverageGap(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	sessionID := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "pass-a", at)

	record := detection.PassRecord{
		OrganizationID: orgID, SessionID: sessionID, EventID: "evt-pass-a", Mode: "full",
		Status: detection.PassStatusBudgetStopped, ErrorCode: "analyzer_current_event_over_budget",
		Coverage: detection.Coverage{
			State: detection.CoveragePartial, TruncationReasons: []string{"current_event_over_budget"},
		},
		TruncationReasons: []string{"current_event_over_budget"},
		ContextOverflow:   true,
		InputTokens:       1234, OutputTokens: 56, LatencyMS: 789,
		ContextHash: "abc123", CreatedAt: at,
	}
	if err := store.RecordDetectionPass(ctx, record); err != nil {
		t.Fatalf("RecordDetectionPass: %v", err)
	}

	var (
		status, errorCode, mode, hash string
		contextOverflow               bool
		inputTokens, outputTokens     int
		latencyMS                     int64
		createdAt                     time.Time
		coverage                      []byte
		truncationReasons             []string
		storedSession                 string
	)
	err := store.pool.QueryRow(ctx, `
SELECT status, error_code, mode, context_overflow, truncation_reasons, coverage,
       input_tokens, output_tokens, latency_ms, context_hash, created_at, session_id::text
FROM runtime_detection_passes
WHERE organization_id=$1 AND event_id=$2`, orgID, record.EventID).Scan(
		&status, &errorCode, &mode, &contextOverflow, &truncationReasons, &coverage,
		&inputTokens, &outputTokens, &latencyMS, &hash, &createdAt, &storedSession)
	if err != nil {
		t.Fatalf("读取 pass 记录: %v", err)
	}
	if status != detection.PassStatusBudgetStopped || errorCode != "analyzer_current_event_over_budget" || mode != "full" {
		t.Fatalf("pass 列不匹配: status=%q error=%q mode=%q", status, errorCode, mode)
	}
	if !contextOverflow {
		t.Fatal("context_overflow 未持久化")
	}
	if len(truncationReasons) != 1 || truncationReasons[0] != "current_event_over_budget" {
		t.Fatalf("truncation_reasons = %v", truncationReasons)
	}
	if inputTokens != 1234 || outputTokens != 56 || latencyMS != 789 || hash != "abc123" {
		t.Fatalf("用量列不匹配: %d/%d/%d/%s", inputTokens, outputTokens, latencyMS, hash)
	}
	if !createdAt.Equal(at) {
		t.Fatalf("created_at = %s，期望 %s", createdAt, at)
	}
	if storedSession != sessionID {
		t.Fatalf("session_id = %q，期望 %q", storedSession, sessionID)
	}
	var storedCoverage detection.Coverage
	if err := json.Unmarshal(coverage, &storedCoverage); err != nil {
		t.Fatalf("coverage JSON: %v", err)
	}
	if storedCoverage.State != detection.CoveragePartial {
		t.Fatalf("coverage.state = %q", storedCoverage.State)
	}
	if reasonsJSON, err := json.Marshal(storedCoverage.TruncationReasons); err != nil ||
		string(reasonsJSON) != `["current_event_over_budget"]` {
		t.Fatalf("coverage.truncation_reasons = %s (%v)", reasonsJSON, err)
	}
}

// A synchronous pass may not have an internal session yet; the row must still
// be recorded with a NULL session_id.
func TestRecordDetectionPassAllowsMissingSession(t *testing.T) {
	store, ctx, orgID, _ := alertTestSetup(t)

	record := detection.PassRecord{
		OrganizationID: orgID, Mode: "sync", EventID: "evt-pass-sync",
		Status: detection.PassStatusSkipped, ErrorCode: "no_facts",
		Coverage: detection.Coverage{State: detection.CoveragePartial},
	}
	if err := store.RecordDetectionPass(ctx, record); err != nil {
		t.Fatalf("RecordDetectionPass: %v", err)
	}

	var sessionMissing bool
	var truncationReasons []string
	if err := store.pool.QueryRow(ctx, `
SELECT session_id IS NULL, truncation_reasons
FROM runtime_detection_passes
WHERE organization_id=$1 AND event_id=$2`, orgID, record.EventID).Scan(&sessionMissing, &truncationReasons); err != nil {
		t.Fatalf("读取 pass 记录: %v", err)
	}
	if !sessionMissing {
		t.Fatal("空 session_id 应写入 NULL")
	}
	if len(truncationReasons) != 0 {
		t.Fatalf("truncation_reasons 应为空数组，实际 %v", truncationReasons)
	}
}
