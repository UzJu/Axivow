package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/audit"
)

// TestCancelAssessmentCancelsPendingSandboxTasks 验证取消 run 会在同一事务内
// 取消其 queued/running 沙箱任务，任务不会因 run 不再是 sandbox_pending 而
// 永远留在队列里。
func TestCancelAssessmentCancelsPendingSandboxTasks(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "cancel", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','cancel') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state) VALUES($1,$2,'v1','h1','uploaded') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	insertRun := func(hash, state string) string {
		t.Helper()
		var id string
		if err := store.pool.QueryRow(ctx, `
INSERT INTO assessment_runs(organization_id,asset_version_id,request_hash,state,detectors)
VALUES($1,$2,$3,$4,'["ai"]'::jsonb) RETURNING id`, org, version, hash, state).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	queuedRun := insertRun("cancel-queued", "sandbox_pending")
	if _, err := store.CreateSandboxTask(ctx, assessment.SandboxTaskSpec{
		OrganizationID: org, AssessmentRunID: queuedRun, ContentHash: "h1",
		PolicyRevision: "p1", TriggerMode: "all", Origin: "auto",
	}); err != nil {
		t.Fatal(err)
	}
	runningRun := insertRun("cancel-running", "sandbox_pending")
	runningTask, err := store.CreateSandboxTask(ctx, assessment.SandboxTaskSpec{
		OrganizationID: org, AssessmentRunID: runningRun, ContentHash: "h1",
		PolicyRevision: "p1", TriggerMode: "all", Origin: "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `
UPDATE sandbox_tasks SET state='running', attempt=1, claimed_at=now(), lease_expires_at=now()+interval '10 minutes'
WHERE id=$1`, runningTask.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE assessment_runs SET state='sandbox_running' WHERE id=$1`, runningRun); err != nil {
		t.Fatal(err)
	}

	for _, runID := range []string{queuedRun, runningRun} {
		run, err := store.CancelAssessment(ctx, org, runID)
		if err != nil {
			t.Fatalf("CancelAssessment(%s): %v", runID, err)
		}
		if run.State != assessment.RunCancelled || run.CompletedAt == nil {
			t.Fatalf("run %s not cancelled: %+v", runID, run)
		}
	}

	var state, lastError string
	var claimedAt, leaseExpiresAt *time.Time
	if err := store.pool.QueryRow(ctx, `
SELECT state,last_error,claimed_at,lease_expires_at FROM sandbox_tasks WHERE organization_id=$1 ORDER BY created_at`, org).
		Scan(&state, &lastError, &claimedAt, &leaseExpiresAt); err != nil {
		t.Fatal(err)
	}
	if state != "cancelled" || lastError != "run_cancelled" {
		t.Fatalf("task state=%q last_error=%q, want cancelled/run_cancelled", state, lastError)
	}
	if claimedAt != nil || leaseExpiresAt != nil {
		t.Fatalf("cancelled task kept claim/lease: claimed=%v lease=%v", claimedAt, leaseExpiresAt)
	}
	// run 已取消，任务不再可领取。
	if _, err := store.ClaimSandboxTask(ctx); !errors.Is(err, assessment.ErrNotFound) {
		t.Fatalf("cancelled run's task still claimable: %v", err)
	}

	records, _, err := store.ListAuditRecords(ctx, org, audit.Filter{Action: "assessment.sandbox.cancel"})
	if err != nil {
		t.Fatalf("ListAuditRecords: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("cancel audit records = %d, want 2", len(records))
	}
	for _, rec := range records {
		if rec.ActorType != "system" || rec.Diff["reason"] != "run_cancelled" {
			t.Fatalf("unexpected cancel audit: %+v", rec)
		}
	}
}
