package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// TestClaimNextRunRespectsConfiguredLease 验证快速阶段的领取窗口可覆盖默认的
// 15 分钟：长 AI 任务在配置窗口内不会被第二个 Worker 重复领取。
func TestClaimNextRunRespectsConfiguredLease(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "lease", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','lease') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state) VALUES($1,$2,'v1','h1','uploaded') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, org, version, "request", []string{"ai"})
	if err != nil {
		t.Fatal(err)
	}

	store.ConfigureAssessmentLease(50 * time.Minute)
	claimed, err := store.ClaimNextRun(ctx)
	if err != nil || claimed.ID != run.ID || claimed.Attempt != 1 {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	// 20 分钟超过默认 15 分钟窗口，但仍在配置的 50 分钟窗口内。
	if _, err := store.pool.Exec(ctx, `UPDATE assessment_runs SET claimed_at=now()-interval '20 minutes' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimNextRun(ctx); !errors.Is(err, assessment.ErrNotFound) {
		t.Fatalf("run within configured lease must not be re-claimed: %v", err)
	}

	// 窗口缩短后同一 run 可以恢复，attempt 递增。
	store.ConfigureAssessmentLease(10 * time.Minute)
	again, err := store.ClaimNextRun(ctx)
	if err != nil || again.ID != run.ID || again.Attempt != 2 {
		t.Fatalf("reclaim after window expiry=%+v err=%v", again, err)
	}
}

func TestAssessmentFastStageCreatesSandboxTaskAndKeepsRunPending(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "fast-stage", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','fast-stage') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state) VALUES($1,$2,'v1','h1','uploaded') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, org, version, "request", []string{"static", "sandbox"}, assessment.RequestConfig{SandboxPolicyRevision: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimNextRun(ctx)
	if err != nil || claimed.ID != run.ID {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	finding := assessment.Finding{
		OrganizationID: org, AssessmentRunID: run.ID, AssetID: asset, AssetVersionID: &version,
		ContentHash: "h1", Category: "test", Severity: assessment.SeverityLow,
		Detector: "static", DetectorVersion: "static-test",
	}
	created, err := store.CompleteFastStage(ctx, claimed, []assessment.Finding{finding}, assessment.RunSandboxPending,
		map[string]any{"stage_states": map[string]string{"static": "completed", "sandbox": "pending"}},
		&assessment.SandboxTaskSpec{
			OrganizationID: org, AssessmentRunID: run.ID, ContentHash: "h1",
			PolicyRevision: "p1", TriggerMode: "all", Origin: "auto",
		})
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("sandbox task insert must report created")
	}
	current, err := store.GetRun(ctx, org, run.ID)
	if err != nil || current.State != assessment.RunSandboxPending {
		t.Fatalf("run=%+v err=%v", current, err)
	}
	if current.CompletedAt != nil {
		t.Fatalf("sandbox_pending must not set completed_at: %v", current.CompletedAt)
	}
	var findings int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM findings WHERE assessment_run_id=$1`, run.ID).Scan(&findings); err != nil || findings != 1 {
		t.Fatalf("findings=%d err=%v", findings, err)
	}
	var taskPolicy string
	if err := store.pool.QueryRow(ctx, `SELECT policy_revision FROM sandbox_tasks WHERE assessment_run_id=$1`, run.ID).Scan(&taskPolicy); err != nil || taskPolicy != "p1" {
		t.Fatalf("sandbox task policy=%q err=%v", taskPolicy, err)
	}
	// 快速阶段恢复不再领取 sandbox_pending；租约归 sandbox_tasks 所有。
	if _, err := store.pool.Exec(ctx, `UPDATE assessment_runs SET claimed_at=now()-interval '16 minutes' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimNextRun(ctx); !errors.Is(err, assessment.ErrNotFound) {
		t.Fatalf("sandbox_pending run claimed by fast worker: %v", err)
	}

	// 无沙箱阶段时按终态聚合写入 completed_at。
	terminalRun, err := store.CreateRun(ctx, org, version, "request-terminal", []string{"static"})
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := store.ClaimNextRun(ctx)
	if err != nil || terminal.ID != terminalRun.ID {
		t.Fatalf("terminal claim=%+v err=%v", terminal, err)
	}
	if _, err := store.CompleteFastStage(ctx, terminal, nil, assessment.RunCompleted, map[string]any{"stage_states": map[string]string{"static": "completed"}}, nil); err != nil {
		t.Fatal(err)
	}
	done, err := store.GetRun(ctx, org, terminalRun.ID)
	if err != nil || done.State != assessment.RunCompleted || done.CompletedAt == nil {
		t.Fatalf("terminal run=%+v err=%v", done, err)
	}
}
