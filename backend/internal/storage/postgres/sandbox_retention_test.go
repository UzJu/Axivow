package postgres

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

func TestCreateAutoRunReportsCreatedOnlyForNewRows(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)

	first, created, err := store.CreateAutoRun(ctx, org, version, "auto-hash", "policy-1", "auto", []string{"ai"}, assessment.RequestConfig{})
	if err != nil {
		t.Fatalf("first CreateAutoRun: %v", err)
	}
	if !created {
		t.Fatal("first insert must report created=true")
	}

	second, created, err := store.CreateAutoRun(ctx, org, version, "auto-hash", "policy-1", "auto", []string{"ai"}, assessment.RequestConfig{})
	if err != nil {
		t.Fatalf("duplicate CreateAutoRun: %v", err)
	}
	if created {
		t.Fatal("idempotent duplicate must report created=false")
	}
	if second.ID != first.ID {
		t.Fatalf("duplicate returned run %s, want %s", second.ID, first.ID)
	}
}

func TestDeleteExpiredAssessmentEvidenceUsesSkillContentRetention(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)
	runID := insertSweepRun(t, store, org, version, "r-expired", "backfill", "completed",
		`{"stage_states":{"static":"completed","sandbox":"completed"}}`, 1, ptrTime(time.Now()))
	if _, err := store.pool.Exec(ctx, `
UPDATE skill_contents SET retention_until=now()-interval '1 day'
WHERE organization_id=$1 AND sha256='h1'`, org); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin,state)
VALUES($1,$2,'h1','sandbox-1','backfill','completed')`, org, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin,state)
VALUES($1,$2,'h1','sandbox-2','backfill','queued')`, org, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_runs(organization_id,assessment_run_id,content_hash,policy_revision,attempt,state,activation)
VALUES($1,$2,'h1','sandbox-1',1,'completed','activated')`, org, runID); err != nil {
		t.Fatal(err)
	}

	deleted, err := store.DeleteExpiredAssessmentEvidence(ctx, time.Now())
	if err != nil {
		t.Fatalf("DeleteExpiredAssessmentEvidence: %v", err)
	}
	// One terminal task + one evidence row; the queued task must remain.
	if deleted != 2 {
		t.Fatalf("deleted=%d want 2", deleted)
	}
	var evidence, terminal, queued int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM sandbox_runs WHERE assessment_run_id=$1`, runID).Scan(&evidence); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `
SELECT count(*) FROM sandbox_tasks WHERE assessment_run_id=$1 AND state='completed'`, runID).Scan(&terminal); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `
SELECT count(*) FROM sandbox_tasks WHERE assessment_run_id=$1 AND state='queued'`, runID).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if evidence != 0 || terminal != 0 || queued != 1 {
		t.Fatalf("evidence=%d terminal=%d queued=%d", evidence, terminal, queued)
	}

	// Future retention must not delete anything.
	if _, err := store.pool.Exec(ctx, `
UPDATE skill_contents SET retention_until=now()+interval '1 day'
WHERE organization_id=$1 AND sha256='h1'`, org); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_runs(organization_id,assessment_run_id,content_hash,policy_revision,attempt,state,activation)
VALUES($1,$2,'h1','sandbox-1',2,'completed','activated')`, org, runID); err != nil {
		t.Fatal(err)
	}
	deleted, err = store.DeleteExpiredAssessmentEvidence(ctx, time.Now())
	if err != nil || deleted != 0 {
		t.Fatalf("future retention deleted=%d err=%v", deleted, err)
	}
}
