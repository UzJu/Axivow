package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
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

// TestCompleteFastStagePreservesExecutedSandboxStage 验证快速阶段瞬时重试不会
// 抹掉此前已执行的沙箱阶段：旧 stage_states.sandbox 与 sandbox 摘要保留，
// 终态按合并后的阶段聚合而不是误报 completed。
func TestCompleteFastStagePreservesExecutedSandboxStage(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "retry-sandbox", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','retry-sandbox') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state) VALUES($1,$2,'v1','h1','uploaded') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, org, version, "retry", []string{"static", "ai", "sandbox"}, assessment.RequestConfig{SandboxPolicyRevision: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimNextRun(ctx)
	if err != nil || claimed.ID != run.ID {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	if _, err := store.CompleteFastStage(ctx, claimed, nil, assessment.RunSandboxPending,
		map[string]any{"stage_states": map[string]string{"static": "completed", "ai": "completed", "sandbox": "pending"}},
		&assessment.SandboxTaskSpec{
			OrganizationID: org, AssessmentRunID: run.ID, ContentHash: "h1",
			PolicyRevision: "p1", TriggerMode: "all", Origin: "auto",
		}); err != nil {
		t.Fatal(err)
	}
	task, err := store.ClaimSandboxTask(ctx)
	if err != nil {
		t.Fatalf("claim sandbox task: %v", err)
	}
	// 沙箱执行失败：写入 sandbox 摘要并把阶段记为 failed。
	if err := store.FinishSandboxTask(ctx, task,
		sandbox.Observation{State: "failed", Activation: "unknown", ContentHash: "h1"}, nil, "failed",
		map[string]any{
			"sandbox":      map[string]any{"state": "failed"},
			"stage_states": map[string]string{"sandbox": "failed"},
		}); err != nil {
		t.Fatalf("FinishSandboxTask: %v", err)
	}
	failed, err := store.GetRun(ctx, org, run.ID)
	if err != nil || failed.State != assessment.RunPartial {
		t.Fatalf("run after sandbox failure=%+v err=%v, want partial", failed, err)
	}

	// 模拟瞬时失败重试：run 回到 queued，快速阶段重新领取并再次成功。
	if _, err := store.pool.Exec(ctx, `UPDATE assessment_runs SET state='queued', completed_at=NULL WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	retried, err := store.ClaimNextRun(ctx)
	if err != nil || retried.ID != run.ID || retried.Attempt != 2 {
		t.Fatalf("retry claim=%+v err=%v", retried, err)
	}
	if _, err := store.CompleteFastStage(ctx, retried, nil, assessment.RunCompleted,
		map[string]any{"stage_states": map[string]string{"static": "completed", "ai": "completed"}}, nil); err != nil {
		t.Fatalf("CompleteFastStage retry: %v", err)
	}

	final, err := store.GetRun(ctx, org, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final.State == assessment.RunCompleted {
		t.Fatalf("sandbox failure overwritten by fast-stage retry: %+v", final)
	}
	if final.State != assessment.RunPartial {
		t.Fatalf("final state = %s, want partial", final.State)
	}
	stages := decodeStageStates(final.ExecutionDetails["stage_states"])
	if stages["sandbox"] != "failed" || stages["static"] != "completed" || stages["ai"] != "completed" {
		t.Fatalf("stage_states = %v", stages)
	}
	summary, ok := final.ExecutionDetails["sandbox"].(map[string]any)
	if !ok || summary["state"] != "failed" {
		t.Fatalf("sandbox summary not preserved: %+v", final.ExecutionDetails["sandbox"])
	}
}
