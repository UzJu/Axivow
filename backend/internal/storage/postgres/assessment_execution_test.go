package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

func TestAssessmentExecutionRecoveryFencingAndBudget(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "assessment-org", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','synthetic-skill') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES($1,$2,'v1','hash') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRun(ctx, "00000000-0000-4000-8000-000000000099", version, "foreign", []string{"static"}); !errors.Is(err, assessment.ErrNotFound) {
		t.Fatalf("foreign version accepted: %v", err)
	}
	run, err := store.CreateRun(ctx, org, version, "request", []string{"static"}, assessment.RequestConfig{ModelRevision: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.ClaimNextRun(ctx)
	if err != nil || first.ID != run.ID || first.Attempt != 1 {
		t.Fatalf("claim failed: %+v %v", first, err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE assessment_runs SET claimed_at=now()-interval '16 minutes' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	second, err := store.ClaimNextRun(ctx)
	if err != nil || second.Attempt != 2 {
		t.Fatalf("recovery failed: %+v %v", second, err)
	}
	if err := store.CompleteAssessment(ctx, first, nil, assessment.RunCompleted, nil); err == nil {
		t.Fatal("stale attempt completed")
	}
	if err := store.UpdateAssessmentProgress(ctx, second, "ai_running", map[string]any{"static": "static-0.2.0"}); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteAssessment(ctx, second, nil, assessment.RunCompleted, map[string]any{"static": "done"}); err != nil {
		t.Fatal(err)
	}
	current, err := store.GetRun(ctx, org, run.ID)
	if err != nil || current.State != assessment.RunCompleted || current.RequestConfig.ModelRevision != "r1" {
		t.Fatalf("completion lost fields: %+v %v", current, err)
	}
	if err := store.ReserveModelTokens(ctx, "profile", "2026-11-01", 60, 100); err != nil {
		t.Fatal(err)
	}
	if err := store.ReserveModelTokens(ctx, "profile", "2026-11-01", 60, 100); err == nil {
		t.Fatal("budget exceeded")
	}
	if err := store.ReleaseModelTokens(ctx, "profile", "2026-11-01", 40); err != nil {
		t.Fatal(err)
	}
	if err := store.ReserveModelTokens(ctx, "profile", "2026-11-01", 60, 100); err != nil {
		t.Fatal(err)
	}
}
