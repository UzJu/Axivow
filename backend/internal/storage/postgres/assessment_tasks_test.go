package postgres

import (
	"context"
	"github.com/UzJu/Axivow/backend/internal/assessment"
	"testing"
)

func TestSkillTaskCenterAndDispositionHistory(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "task-center", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','skill:review-demo') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES($1,$2,'v1','demo-content') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, org, version, "request-1", []string{"static"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRun(ctx, org, version, "request-2", []string{"static", "ai"}); err != nil {
		t.Fatal(err)
	}
	page, err := store.ListSkillTasks(ctx, org, assessment.TaskFilter{Query: "review-demo", Limit: 20})
	if err != nil || page.Total != 2 {
		t.Fatalf("task list: %+v %v", page, err)
	}
	ai, err := store.ListSkillTasks(ctx, org, assessment.TaskFilter{Mode: "ai"})
	if err != nil || ai.Total != 1 {
		t.Fatalf("mode filter failed: %v", err)
	}
	task, err := store.GetSkillTask(ctx, org, run.ID)
	if err != nil || task.AssetID != asset || task.AssetName != "skill:review-demo" {
		t.Fatalf("task metadata: %+v %v", task, err)
	}
	if _, err := store.GetSkillTask(ctx, "00000000-0000-4000-8000-000000000099", run.ID); err != assessment.ErrNotFound {
		t.Fatal("foreign task exposed")
	}
	var finding string
	if err := store.pool.QueryRow(ctx, `INSERT INTO findings(organization_id,assessment_run_id,asset_id,asset_version_id,content_hash,category,severity,detector) VALUES($1,$2,$3,$4,'demo-content','dangerous.shell','high','static') RETURNING id`, org, run.ID, asset, version).Scan(&finding); err != nil {
		t.Fatal(err)
	}
	state := assessment.FindingFalsePositive
	comment := "Synthetic review rationale"
	if _, err := store.UpdateFinding(ctx, org, finding, assessment.FindingPatch{State: &state, Comment: &comment, ActorID: "reviewer", ActorName: "Reviewer"}); err != nil {
		t.Fatal(err)
	}
	history, err := store.ListTaskDispositions(ctx, org, run.ID, 200, 0)
	if err != nil || history.Total != 1 || len(history.Items) != 1 || history.Items[0].Comment != comment || history.Items[0].PreviousState != "open" || history.Items[0].ActorName != "Reviewer" {
		t.Fatalf("history missing: %+v %v", history, err)
	}
	task, err = store.GetSkillTask(ctx, org, run.ID)
	if err != nil || task.Risks.High != 1 {
		t.Fatal("risk counts missing")
	}
	bad := "00000000-0000-4000-8000-000000000099"
	if _, err := store.UpdateFinding(ctx, org, finding, assessment.FindingPatch{AssigneeID: &bad}); err != assessment.ErrInvalidPatch {
		t.Fatalf("foreign assignee accepted: %v", err)
	}
}
