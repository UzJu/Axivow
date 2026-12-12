package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

func TestSandboxTaskClaimAndRelease(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "sandbox-smoke", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','sandbox-smoke') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state) VALUES($1,$2,'v1','h1','uploaded') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, org, version, "h1", []string{"sandbox"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE assessment_runs SET state='sandbox_pending' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateSandboxTask(ctx, assessment.SandboxTaskSpec{
		OrganizationID: org, AssessmentRunID: run.ID, ContentHash: "h1",
		PolicyRevision: "p1", TriggerMode: "all", Origin: "auto",
	}); err != nil {
		t.Fatal(err)
	}
	task, err := store.ClaimSandboxTask(ctx)
	if err != nil || task.AssessmentRunID != run.ID {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	if err := store.ReleaseSandboxTask(ctx, task, 1, time.Now().Add(-time.Second), "runner unavailable", nil); err != nil {
		t.Fatal(err)
	}
	got, err := store.ClaimSandboxTask(ctx)
	if err != nil || got.Attempt != task.Attempt+1 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}
