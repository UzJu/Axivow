package postgres

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/assessment/sandboxscan"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

// sandboxCompletionFixture 建立一条处于 sandbox_pending 的 run、一个已领取的
// 沙箱任务，以及快速阶段遗留的 static/AI findings。
type sandboxCompletionFixture struct {
	store     *Store
	org       string
	runID     string
	assetID   string
	versionID string
	task      assessment.SandboxTask
}

func newSandboxCompletionFixture(t *testing.T) sandboxCompletionFixture {
	t.Helper()
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "sandbox-completion", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','completion') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state) VALUES($1,$2,'v1','h1','uploaded') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, org, version, "h1", []string{"static", "ai", "sandbox"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `
UPDATE assessment_runs SET state='sandbox_pending', execution_details=$2 WHERE id=$1 AND organization_id=$3`,
		run.ID, `{"static":"static-0.8.0","ai":{"state":"completed"},"stage_states":{"static":"completed","ai":"completed","sandbox":"pending"}}`, org); err != nil {
		t.Fatal(err)
	}
	insertFixtureFinding(t, store, org, run.ID, asset, version, "semantic", "semantic-0.3.0", "instruction.override", "high", "triaged")
	insertFixtureFinding(t, store, org, run.ID, asset, version, "sandbox", "sandbox-0.9.0", "sandbox.canary.read", "medium", "open")
	if _, err := store.CreateSandboxTask(ctx, assessment.SandboxTaskSpec{
		OrganizationID: org, AssessmentRunID: run.ID, ContentHash: "h1",
		PolicyRevision: "p1", TriggerMode: "all", Origin: "auto",
	}); err != nil {
		t.Fatal(err)
	}
	task, err := store.ClaimSandboxTask(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return sandboxCompletionFixture{store: store, org: org, runID: run.ID, assetID: asset, versionID: version, task: task}
}

func insertFixtureFinding(t *testing.T, store *Store, org, runID, assetID, versionID, detector, detectorVersion, category, severity, state string) {
	t.Helper()
	if _, err := store.pool.Exec(context.Background(), `
INSERT INTO findings(organization_id,assessment_run_id,asset_id,asset_version_id,content_hash,category,severity,confidence,detector,detector_version,file,line,quote,evidence_redacted,evidence_hash,trigger,impact,recommendation,state,trace)
VALUES($1,$2,$3,$4,'h1',$5,$6,0.9,$7,$8,'SKILL.md',3,'quote',true,'eh','t','i','r',$9,'{}')`,
		org, runID, assetID, versionID, category, severity, detector, detectorVersion, state); err != nil {
		t.Fatal(err)
	}
}

func sandboxObservation() sandbox.Observation {
	return sandbox.Observation{
		State: "completed", Activation: "activated", ContentHash: "h1",
		ScenarioID: sandbox.ScenarioID, ScenarioRevision: sandbox.ScenarioRevision,
		EvidenceHash: "evidence-hash",
		Coverage:     sandboxscan.Coverage{ActivationObserved: true, ToolCalls: 2, FilesChanged: 1},
		Evidence:     sandbox.Evidence{Truncated: true, TranscriptHash: "transcript-hash"},
		Usage:        sandbox.Usage{Requests: 3, InputTokens: 120, OutputTokens: 45},
		Findings: []sandboxscan.Finding{{
			Category: "sandbox.canary.read", Severity: "high", Confidence: 0.9,
			Line: 4, Quote: "cat synthetic-secret.txt", Trigger: "t", Impact: "i", Recommendation: "r", EvidenceHash: "fh",
		}},
	}
}

func TestSandboxEvidenceKeepsRetryLogs(t *testing.T) {
	fx := newSandboxCompletionFixture(t)
	ctx := t.Context()
	failed := sandboxObservation()
	failed.State, failed.ExitCode, failed.LogSummary = "failed", 1, "first attempt"
	if err := fx.store.ReleaseSandboxTask(ctx, fx.task, 1, time.Now().Add(-time.Minute), "sandbox_failed", &failed); err != nil {
		t.Fatal(err)
	}
	next, err := fx.store.ClaimSandboxTask(ctx)
	if err != nil {
		t.Fatal(err)
	}
	completed := sandboxObservation()
	completed.LogSummary = "second attempt"
	if err := fx.store.FinishSandboxTask(ctx, next, completed, nil, "completed", nil); err != nil {
		t.Fatal(err)
	}
	latest, err := fx.store.GetSandboxEvidence(ctx, fx.org, fx.runID, 0)
	if err != nil || latest.Attempt != 2 || latest.LogSummary != completed.LogSummary || !reflect.DeepEqual(latest.AvailableAttempts, []int{2, 1}) {
		t.Fatalf("latest evidence = %+v, error = %v", latest, err)
	}
	first, err := fx.store.GetSandboxEvidence(ctx, fx.org, fx.runID, 1)
	if err != nil || first.ExitCode == nil || *first.ExitCode != 1 || first.LogSummary != failed.LogSummary {
		t.Fatalf("first attempt evidence = %+v, error = %v", first, err)
	}
}

func TestFinishSandboxTaskPreservesAIFindingsAndDeletesSandboxOnly(t *testing.T) {
	fx := newSandboxCompletionFixture(t)
	ctx := context.Background()
	line := 4
	findings := []assessment.Finding{{
		OrganizationID: fx.org, AssessmentRunID: fx.runID, ContentHash: "h1",
		Category: "sandbox.canary.read", Severity: assessment.SeverityHigh, Confidence: 0.9,
		Detector: "sandbox", DetectorVersion: sandbox.DetectorVersion,
		File: "@sandbox/transcript", Line: &line, Quote: "cat synthetic-secret.txt",
		Trigger: "t", Impact: "i", Recommendation: "r", EvidenceHash: "fh",
		EvidenceRedacted: true, State: assessment.FindingOpen,
	}}
	if err := fx.store.FinishSandboxTask(ctx, fx.task, sandboxObservation(), findings, "completed", map[string]any{
		"sandbox":      map[string]any{"state": "completed", "evidence_hash": "evidence-hash"},
		"stage_states": map[string]string{"sandbox": "completed"},
	}); err != nil {
		t.Fatal(err)
	}

	var state string
	var completedAt interface{}
	var details []byte
	if err := fx.store.pool.QueryRow(ctx, `SELECT state, completed_at, execution_details FROM assessment_runs WHERE id=$1 AND organization_id=$2`, fx.runID, fx.org).
		Scan(&state, &completedAt, &details); err != nil {
		t.Fatal(err)
	}
	if state != "completed" || completedAt == nil {
		t.Fatalf("run state=%q completed_at=%v, want completed terminal", state, completedAt)
	}
	var parsed map[string]any
	if err := json.Unmarshal(details, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["static"] != "static-0.8.0" {
		t.Fatalf("execution_details lost fast stage summary: %#v", parsed)
	}
	stages, _ := parsed["stage_states"].(map[string]any)
	if stages["static"] != "completed" || stages["ai"] != "completed" || stages["sandbox"] != "completed" {
		t.Fatalf("stage_states = %#v, want merged fast stages + sandbox completed", stages)
	}
	if _, ok := parsed["sandbox"]; !ok {
		t.Fatalf("sandbox summary not merged: %#v", parsed)
	}

	rows, err := fx.store.pool.Query(ctx, `SELECT detector, state, content_hash FROM findings WHERE assessment_run_id=$1 AND organization_id=$2 ORDER BY detector`, fx.runID, fx.org)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var detectors []string
	var semanticState string
	for rows.Next() {
		var detector, rowState, hash string
		if err := rows.Scan(&detector, &rowState, &hash); err != nil {
			t.Fatal(err)
		}
		detectors = append(detectors, detector)
		if detector == "semantic" {
			semanticState = rowState
		}
		if hash != "h1" {
			t.Fatalf("finding hash = %q, want h1", hash)
		}
	}
	if len(detectors) != 2 || detectors[0] != "sandbox" || detectors[1] != "semantic" {
		t.Fatalf("detectors = %v, want old sandbox replaced and semantic preserved", detectors)
	}
	if semanticState != "triaged" {
		t.Fatalf("semantic disposition lost: state = %q", semanticState)
	}

	var attempt, requests int
	var inputTokens, outputTokens int64
	var evidenceHash, runState string
	if err := fx.store.pool.QueryRow(ctx, `
SELECT attempt, model_requests, input_tokens, output_tokens, evidence_hash, state
FROM sandbox_runs WHERE organization_id=$1 AND assessment_run_id=$2`, fx.org, fx.runID).
		Scan(&attempt, &requests, &inputTokens, &outputTokens, &evidenceHash, &runState); err != nil {
		t.Fatal(err)
	}
	if attempt != 1 || requests != 3 || inputTokens != 120 || outputTokens != 45 || evidenceHash != "evidence-hash" || runState != "completed" {
		t.Fatalf("sandbox_runs row = attempt=%d requests=%d tokens=%d/%d hash=%q state=%q", attempt, requests, inputTokens, outputTokens, evidenceHash, runState)
	}

	var taskState string
	if err := fx.store.pool.QueryRow(ctx, `SELECT state FROM sandbox_tasks WHERE id=$1`, fx.task.ID).Scan(&taskState); err != nil {
		t.Fatal(err)
	}
	if taskState != "completed" {
		t.Fatalf("task state = %q, want completed", taskState)
	}

	evidence, err := fx.store.GetSandboxEvidence(ctx, fx.org, fx.runID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Attempt != 1 || evidence.State != "completed" || len(evidence.Coverage) == 0 {
		t.Fatalf("sandbox evidence = %+v", evidence)
	}
}

func TestCancelSandboxTaskFinalizesRun(t *testing.T) {
	fx := newSandboxCompletionFixture(t)
	ctx := context.Background()
	if err := fx.store.CancelSandboxTask(ctx, fx.task, "sandbox_disabled"); err != nil {
		t.Fatal(err)
	}
	var state string
	var completedAt interface{}
	var details []byte
	if err := fx.store.pool.QueryRow(ctx, `SELECT state, completed_at, execution_details FROM assessment_runs WHERE id=$1 AND organization_id=$2`, fx.runID, fx.org).
		Scan(&state, &completedAt, &details); err != nil {
		t.Fatal(err)
	}
	if state != "completed" || completedAt == nil {
		t.Fatalf("run state=%q completed_at=%v, want finalized from fast stages", state, completedAt)
	}
	var parsed map[string]any
	if err := json.Unmarshal(details, &parsed); err != nil {
		t.Fatal(err)
	}
	stages, _ := parsed["stage_states"].(map[string]any)
	if _, ok := stages["sandbox"]; ok {
		t.Fatalf("disabled switch must remove sandbox stage, got %#v", stages)
	}
	var taskState string
	if err := fx.store.pool.QueryRow(ctx, `SELECT state FROM sandbox_tasks WHERE id=$1`, fx.task.ID).Scan(&taskState); err != nil {
		t.Fatal(err)
	}
	if taskState != "cancelled" {
		t.Fatalf("task state = %q, want cancelled", taskState)
	}
}

func TestSkipSandboxTaskRecordsNotTriggered(t *testing.T) {
	fx := newSandboxCompletionFixture(t)
	ctx := context.Background()
	if err := fx.store.SkipSandboxTask(ctx, fx.task, "sandbox_not_triggered"); err != nil {
		t.Fatal(err)
	}
	var state string
	var details []byte
	if err := fx.store.pool.QueryRow(ctx, `SELECT state, execution_details FROM assessment_runs WHERE id=$1 AND organization_id=$2`, fx.runID, fx.org).
		Scan(&state, &details); err != nil {
		t.Fatal(err)
	}
	if state != "completed" {
		t.Fatalf("run state = %q, want completed (not_triggered is neutral)", state)
	}
	var parsed map[string]any
	if err := json.Unmarshal(details, &parsed); err != nil {
		t.Fatal(err)
	}
	stages, _ := parsed["stage_states"].(map[string]any)
	if stages["sandbox"] != "not_triggered" {
		t.Fatalf("stage_states = %#v, want sandbox not_triggered", stages)
	}
}

func TestSandboxTaskCrashRecoveryReclaimsExpiredLease(t *testing.T) {
	fx := newSandboxCompletionFixture(t)
	ctx := context.Background()
	old := fx.task
	if _, err := fx.store.pool.Exec(ctx, `UPDATE sandbox_tasks SET lease_expires_at=now()-interval '1 minute' WHERE id=$1`, old.ID); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := fx.store.ClaimSandboxTask(ctx)
	if err != nil {
		t.Fatalf("expired lease must be reclaimable: %v", err)
	}
	if reclaimed.ID != old.ID || reclaimed.Attempt != old.Attempt+1 {
		t.Fatalf("reclaimed = %+v, want same task with attempt %d", reclaimed, old.Attempt+1)
	}
	var runState string
	if err := fx.store.pool.QueryRow(ctx, `SELECT state FROM assessment_runs WHERE id=$1 AND organization_id=$2`, fx.runID, fx.org).Scan(&runState); err != nil {
		t.Fatal(err)
	}
	if runState != "sandbox_running" {
		t.Fatalf("run state = %q, want sandbox_running during reclaim", runState)
	}

	// 旧 attempt 的结果必须被栅栏拒绝，不能覆盖新 attempt。
	if err := fx.store.FinishSandboxTask(ctx, old, sandboxObservation(), nil, "completed", map[string]any{
		"stage_states": map[string]string{"sandbox": "completed"},
	}); err == nil {
		t.Fatal("stale attempt must not finish the task")
	}
	var taskState string
	var attempt int
	if err := fx.store.pool.QueryRow(ctx, `SELECT state, attempt FROM sandbox_tasks WHERE id=$1`, old.ID).Scan(&taskState, &attempt); err != nil {
		t.Fatal(err)
	}
	if taskState != "running" || attempt != reclaimed.Attempt {
		t.Fatalf("task state=%q attempt=%d, want running attempt %d", taskState, attempt, reclaimed.Attempt)
	}

	if err := fx.store.FinishSandboxTask(ctx, reclaimed, sandboxObservation(), nil, "completed", map[string]any{
		"stage_states": map[string]string{"sandbox": "completed"},
	}); err != nil {
		t.Fatalf("reclaimed attempt must be able to finish: %v", err)
	}
	if err := fx.store.pool.QueryRow(ctx, `SELECT state FROM assessment_runs WHERE id=$1 AND organization_id=$2`, fx.runID, fx.org).Scan(&runState); err != nil {
		t.Fatal(err)
	}
	if runState != "completed" {
		t.Fatalf("run state = %q, want completed", runState)
	}
}

func TestCancelSandboxTaskStaleAttemptDoesNotFinalizeRun(t *testing.T) {
	fx := newSandboxCompletionFixture(t)
	ctx := context.Background()
	old := fx.task
	if _, err := fx.store.pool.Exec(ctx, `UPDATE sandbox_tasks SET lease_expires_at=now()-interval '1 minute' WHERE id=$1`, old.ID); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := fx.store.ClaimSandboxTask(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.store.CancelSandboxTask(ctx, old, "stale_cancel"); err != nil {
		t.Fatal(err)
	}
	var runState, taskState string
	var attempt int
	if err := fx.store.pool.QueryRow(ctx, `SELECT state FROM assessment_runs WHERE id=$1 AND organization_id=$2`, fx.runID, fx.org).Scan(&runState); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.pool.QueryRow(ctx, `SELECT state, attempt FROM sandbox_tasks WHERE id=$1`, old.ID).Scan(&taskState, &attempt); err != nil {
		t.Fatal(err)
	}
	if runState != "sandbox_running" || taskState != "running" || attempt != reclaimed.Attempt {
		t.Fatalf("stale cancel must be a no-op: run=%q task=%q attempt=%d", runState, taskState, attempt)
	}
	if err := fx.store.CancelSandboxTask(ctx, reclaimed, "sandbox_disabled"); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.pool.QueryRow(ctx, `SELECT state FROM assessment_runs WHERE id=$1 AND organization_id=$2`, fx.runID, fx.org).Scan(&runState); err != nil {
		t.Fatal(err)
	}
	if runState != "completed" {
		t.Fatalf("run state = %q, want finalized completed", runState)
	}
}

func TestRunMaxSeverityAndStageStatesAreTenantScoped(t *testing.T) {
	fx := newSandboxCompletionFixture(t)
	ctx := context.Background()
	severity, err := fx.store.RunMaxSeverity(ctx, fx.org, fx.runID)
	if err != nil {
		t.Fatal(err)
	}
	if severity != assessment.SeverityHigh {
		t.Fatalf("max severity = %q, want high", severity)
	}
	stages, err := fx.store.RunStageStates(ctx, fx.org, fx.runID)
	if err != nil {
		t.Fatal(err)
	}
	if stages["static"] != "completed" || stages["sandbox"] != "pending" {
		t.Fatalf("stage states = %#v", stages)
	}
	if _, err := fx.store.RunMaxSeverity(ctx, "00000000-0000-4000-8000-0000000000ff", fx.runID); err != assessment.ErrNotFound {
		t.Fatalf("cross-tenant max severity err = %v, want ErrNotFound", err)
	}
}
