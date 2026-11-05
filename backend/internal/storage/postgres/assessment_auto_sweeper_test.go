package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// newSweepFixture 创建带 Skill 内容与版本的组织，供自动评估扫描的 DB 用例使用。
func newSweepFixture(t *testing.T) (*Store, context.Context, string, string) {
	t.Helper()
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "sweeper", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','sweeper') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatalf("插入资产: %v", err)
	}
	if err := store.pool.QueryRow(ctx, `
INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state)
VALUES($1,$2,'v1','h1','uploaded') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatalf("插入版本: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO skill_contents(organization_id,sha256,asset_version_id,archive,byte_size)
VALUES($1,'h1',$2,$3,1)`, org, version, []byte("archive")); err != nil {
		t.Fatalf("插入 Skill 内容: %v", err)
	}
	return store, ctx, org, version
}

func insertSweepRun(t *testing.T, store *Store, org, version, hash, origin, state, details string, attempt int, completedAt *time.Time) string {
	t.Helper()
	var id string
	if err := store.pool.QueryRow(context.Background(), `
INSERT INTO assessment_runs
  (organization_id, asset_version_id, request_hash, state, detectors, execution_details, origin, policy_revision, attempt, completed_at)
VALUES ($1,$2,$3,$4,'["ai"]'::jsonb,$5::jsonb,$6,'policy-1',$7,$8)
RETURNING id`, org, version, hash, state, details, origin, attempt, completedAt).Scan(&id); err != nil {
		t.Fatalf("插入 run: %v", err)
	}
	return id
}

func ptrTime(value time.Time) *time.Time { return &value }

func TestSweeperRetryTransientAutoRunsSelectsOnlyTransientFailures(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)
	old := ptrTime(time.Now().Add(-time.Hour))
	recent := ptrTime(time.Now().Add(-5 * time.Minute))

	ids := map[string]string{
		"worker":      insertSweepRun(t, store, org, version, "r-worker", "auto", "failed", `{"error":"assessment_execution_failed"}`, 1, old),
		"unavailable": insertSweepRun(t, store, org, version, "r-unavailable", "backfill", "inconclusive", `{"stage_states":{"ai":"unavailable"}}`, 1, old),
		"timeout":     insertSweepRun(t, store, org, version, "r-timeout", "auto", "inconclusive", `{"ai":"model_timeout","stage_states":{"ai":"timeout"}}`, 1, old),
		"config":      insertSweepRun(t, store, org, version, "r-config", "auto", "inconclusive", `{"ai":"configuration_changed_recreate_assessment","stage_states":{"ai":"config_changed"}}`, 1, old),
		"evidence":    insertSweepRun(t, store, org, version, "r-evidence", "auto", "failed", `{"ai":"evidence_incomplete","stage_states":{"ai":"inconclusive"}}`, 1, old),
		"exhausted":   insertSweepRun(t, store, org, version, "r-exhausted", "auto", "inconclusive", `{"stage_states":{"ai":"unavailable"}}`, 3, old),
		"recent":      insertSweepRun(t, store, org, version, "r-recent", "auto", "inconclusive", `{"stage_states":{"ai":"unavailable"}}`, 1, recent),
		"manual":      insertSweepRun(t, store, org, version, "r-manual", "manual", "inconclusive", `{"stage_states":{"ai":"unavailable"}}`, 1, old),
		"completed":   insertSweepRun(t, store, org, version, "r-completed", "auto", "completed", `{"stage_states":{"ai":"unavailable"}}`, 1, old),
	}

	n, err := store.RetryTransientAutoRuns(ctx, org, time.Now().Add(-30*time.Minute))
	if err != nil {
		t.Fatalf("RetryTransientAutoRuns: %v", err)
	}
	if n != 3 {
		t.Fatalf("reset=%d want 3", n)
	}
	for _, key := range []string{"worker", "unavailable", "timeout"} {
		run, err := store.GetRun(ctx, org, ids[key])
		if err != nil {
			t.Fatalf("GetRun %s: %v", key, err)
		}
		if run.State != assessment.RunQueued || run.CompletedAt != nil {
			t.Fatalf("%s not requeued: state=%s completed=%v", key, run.State, run.CompletedAt)
		}
	}
	for _, key := range []string{"config", "evidence", "exhausted", "recent", "manual", "completed"} {
		run, err := store.GetRun(ctx, org, ids[key])
		if err != nil {
			t.Fatalf("GetRun %s: %v", key, err)
		}
		if run.State == assessment.RunQueued {
			t.Fatalf("%s must not be retried", key)
		}
	}
}

func TestSweeperListSandboxAppendCandidatesFiltersStagesAndTasks(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)
	completed := ptrTime(time.Now())
	const sandboxRevision = "sandbox-current"

	noStage := insertSweepRun(t, store, org, version, "r-no-stage", "auto", "completed",
		`{"stage_states":{"static":"completed","ai":"completed"}}`, 1, completed)
	deferred := insertSweepRun(t, store, org, version, "r-deferred", "auto", "partial",
		`{"stage_states":{"static":"completed","sandbox":"deferred"}}`, 1, completed)
	notTriggered := insertSweepRun(t, store, org, version, "r-not-triggered", "auto", "completed",
		`{"stage_states":{"static":"completed","sandbox":"not_triggered"}}`, 1, completed)
	withCurrentTask := insertSweepRun(t, store, org, version, "r-current-task", "auto", "completed",
		`{"stage_states":{"static":"completed"}}`, 1, completed)
	oldTask := insertSweepRun(t, store, org, version, "r-old-task", "auto", "completed",
		`{"stage_states":{"static":"completed"}}`, 1, completed)
	pending := insertSweepRun(t, store, org, version, "r-pending", "auto", "sandbox_pending",
		`{"stage_states":{"static":"completed","sandbox":"pending"}}`, 1, nil)

	if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin)
VALUES($1,$2,'h1',$3,'auto')`, org, withCurrentTask, sandboxRevision); err != nil {
		t.Fatalf("插入当前策略任务: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin)
VALUES($1,$2,'h1','sandbox-old','auto')`, org, oldTask); err != nil {
		t.Fatalf("插入旧策略任务: %v", err)
	}

	// 保留期已过的内容版本不进入补建候选。
	var expiredVersion string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state)
SELECT $1, asset_id, 'v-expired', 'h2', 'uploaded' FROM asset_versions WHERE id=$2
RETURNING id`, org, version).Scan(&expiredVersion); err != nil {
		t.Fatalf("插入过期版本: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO skill_contents(organization_id,sha256,asset_version_id,archive,byte_size,retention_until)
VALUES($1,'h2',$2,$3,1,now()-interval '1 hour')`, org, expiredVersion, []byte("archive")); err != nil {
		t.Fatalf("插入过期内容: %v", err)
	}
	insertSweepRun(t, store, org, expiredVersion, "r-expired", "auto", "completed",
		`{"stage_states":{"static":"completed"}}`, 1, completed)

	runs, err := store.ListSandboxAppendCandidates(ctx, org, sandboxRevision, 50)
	if err != nil {
		t.Fatalf("ListSandboxAppendCandidates: %v", err)
	}
	got := map[string]bool{}
	for _, run := range runs {
		got[run.ID] = true
	}
	want := map[string]string{"no-stage": noStage, "deferred": deferred, "old-task": oldTask}
	for name, id := range want {
		if !got[id] {
			t.Fatalf("missing candidate %s (%s)", name, id)
		}
	}
	for name, id := range map[string]string{"not-triggered": notTriggered, "current-task": withCurrentTask, "pending": pending} {
		if got[id] {
			t.Fatalf("%s must not be a candidate", name)
		}
	}
	if len(runs) != 3 {
		t.Fatalf("candidates=%d want 3 (%+v)", len(runs), got)
	}
}

func TestSweeperListSandboxAppendCandidatesRescansAfterEvalRevisionChange(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)
	completed := ptrTime(time.Now())
	const currentRevision = "sandbox-current"

	// 沙箱阶段已在旧策略修订下完成；旧任务为终态（completed）。
	rescan := insertSweepRun(t, store, org, version, "r-rescan", "auto", "completed",
		`{"stage_states":{"static":"completed","sandbox":"completed"}}`, 1, completed)
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin,state,created_at)
VALUES($1,$2,'h1','sandbox-old','auto','completed',now()-interval '1 hour')`,
		org, rescan); err != nil {
		t.Fatalf("插入旧策略任务: %v", err)
	}
	// not_triggered 是按已完成发现得出的判定，不因 eval_revision 变化重扫。
	notTriggered := insertSweepRun(t, store, org, version, "r-not-triggered-old", "auto", "completed",
		`{"stage_states":{"static":"completed","sandbox":"not_triggered"}}`, 1, completed)
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin,state,created_at)
VALUES($1,$2,'h1','sandbox-old','auto','completed',now()-interval '1 hour')`,
		org, notTriggered); err != nil {
		t.Fatalf("插入 not_triggered 旧任务: %v", err)
	}

	runs, err := store.ListSandboxAppendCandidates(ctx, org, currentRevision, 50)
	if err != nil {
		t.Fatalf("ListSandboxAppendCandidates: %v", err)
	}
	if len(runs) != 1 || runs[0].ID != rescan {
		t.Fatalf("eval_revision 递增后仅旧修订的已完成 run 重新成为候选: %+v", runs)
	}

	// 补建后存在当前策略修订任务，不再重复候选。
	if created, err := store.AppendSandboxTask(ctx, assessment.SandboxTaskSpec{
		OrganizationID: org, AssessmentRunID: rescan, ContentHash: "h1",
		PolicyRevision: currentRevision, TriggerMode: "all", Origin: "backfill", Priority: 1,
	}); err != nil || !created {
		t.Fatalf("AppendSandboxTask created=%v err=%v", created, err)
	}
	runs, err = store.ListSandboxAppendCandidates(ctx, org, currentRevision, 50)
	if err != nil {
		t.Fatalf("ListSandboxAppendCandidates after append: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("补建后不应再有候选: %+v", runs)
	}
}

func TestSweeperListSandboxAppendCandidatesUsesLatestTaskRevision(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)
	completed := ptrTime(time.Now())
	const currentRevision = "sandbox-current"

	runID := insertSweepRun(t, store, org, version, "r-multi", "auto", "completed",
		`{"stage_states":{"static":"completed","sandbox":"completed"}}`, 1, completed)
	// 更早的任务属于更旧修订，最近一次任务仍不是当前修订：需要重扫。
	for revision, age := range map[string]string{
		"sandbox-older": "2 hours", "sandbox-old": "1 hour",
	} {
		if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin,state,created_at)
VALUES($1,$2,'h1',$3,'auto','completed',now()-$4::interval)`,
			org, runID, revision, age); err != nil {
			t.Fatalf("插入 %s 任务: %v", revision, err)
		}
	}

	runs, err := store.ListSandboxAppendCandidates(ctx, org, currentRevision, 50)
	if err != nil {
		t.Fatalf("ListSandboxAppendCandidates: %v", err)
	}
	if len(runs) != 1 || runs[0].ID != runID {
		t.Fatalf("最近任务为旧修订时必须重扫: %+v", runs)
	}

	// 最近一次任务已是当前修订（但任务本身已终态）时不再重扫。
	if _, err := store.pool.Exec(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin,state,created_at)
VALUES($1,$2,'h1',$3,'auto','cancelled',now())`, org, runID, currentRevision); err != nil {
		t.Fatalf("插入当前修订任务: %v", err)
	}
	runs, err = store.ListSandboxAppendCandidates(ctx, org, currentRevision, 50)
	if err != nil {
		t.Fatalf("ListSandboxAppendCandidates after current task: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("已有当前修订任务时不应重扫: %+v", runs)
	}
}

func TestSweeperAppendSandboxTaskResetsRunAndCancelsStaleTasks(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)
	runID := insertSweepRun(t, store, org, version, "r-append", "auto", "completed",
		`{"stage_states":{"static":"completed"}}`, 1, ptrTime(time.Now()))
	var oldTaskID string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin,state)
VALUES($1,$2,'h1','sandbox-old','auto','queued') RETURNING id`, org, runID).Scan(&oldTaskID); err != nil {
		t.Fatalf("插入旧任务: %v", err)
	}
	// 旧修订的运行中任务同样必须被取消，避免旧结果回写覆盖新修订的执行。
	var runningTaskID string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin,state)
VALUES($1,$2,'h1','sandbox-running','auto','running') RETURNING id`, org, runID).Scan(&runningTaskID); err != nil {
		t.Fatalf("插入运行中旧任务: %v", err)
	}

	spec := assessment.SandboxTaskSpec{
		OrganizationID: org, AssessmentRunID: runID, ContentHash: "h1",
		PolicyRevision: "sandbox-new", TriggerMode: "all", Origin: "backfill", Priority: 1,
	}
	created, err := store.AppendSandboxTask(ctx, spec)
	if err != nil || !created {
		t.Fatalf("AppendSandboxTask created=%v err=%v", created, err)
	}
	run, err := store.GetRun(ctx, org, runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != assessment.RunSandboxPending || run.CompletedAt != nil {
		t.Fatalf("run=%s completed=%v", run.State, run.CompletedAt)
	}
	var oldState string
	if err := store.pool.QueryRow(ctx, `SELECT state FROM sandbox_tasks WHERE id=$1`, oldTaskID).Scan(&oldState); err != nil {
		t.Fatal(err)
	}
	if oldState != "cancelled" {
		t.Fatalf("stale task state=%s", oldState)
	}
	var runningState string
	if err := store.pool.QueryRow(ctx, `SELECT state FROM sandbox_tasks WHERE id=$1`, runningTaskID).Scan(&runningState); err != nil {
		t.Fatal(err)
	}
	if runningState != "cancelled" {
		t.Fatalf("stale running task state=%s", runningState)
	}
	var priority int
	var origin string
	if err := store.pool.QueryRow(ctx, `
SELECT priority,origin FROM sandbox_tasks WHERE assessment_run_id=$1 AND policy_revision='sandbox-new'`, runID).Scan(&priority, &origin); err != nil {
		t.Fatalf("读取新任务: %v", err)
	}
	if priority != 1 || origin != "backfill" {
		t.Fatalf("priority=%d origin=%s", priority, origin)
	}
	// 再次补建：CAS 未命中，不重复推进。
	if created, err := store.AppendSandboxTask(ctx, spec); err != nil || created {
		t.Fatalf("second append created=%v err=%v", created, err)
	}
}

func TestSweeperMarkSandboxStageRecordsStateWithoutTask(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)
	runID := insertSweepRun(t, store, org, version, "r-mark", "auto", "completed",
		`{"stage_states":{"static":"completed"}}`, 1, ptrTime(time.Now()))

	ok, err := store.MarkSandboxStage(ctx, org, runID, "sandbox-new", "deferred")
	if err != nil || !ok {
		t.Fatalf("MarkSandboxStage ok=%v err=%v", ok, err)
	}
	run, err := store.GetRun(ctx, org, runID)
	if err != nil {
		t.Fatal(err)
	}
	stageStates, _ := run.ExecutionDetails["stage_states"].(map[string]any)
	if stageStates["sandbox"] != "deferred" {
		t.Fatalf("stage_states=%+v", run.ExecutionDetails)
	}
	// deferred 是覆盖缺口：终态从 completed 降为 partial。
	if run.CompletedAt == nil || run.State != assessment.RunPartial {
		t.Fatalf("deferred gap must make run partial: state=%s completed=%v", run.State, run.CompletedAt)
	}
	var tasks int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM sandbox_tasks WHERE assessment_run_id=$1`, runID).Scan(&tasks); err != nil || tasks != 0 {
		t.Fatalf("tasks=%d err=%v", tasks, err)
	}

	// not_triggered 不构成缺口：其余阶段均完成时回到 completed。
	if ok, err := store.MarkSandboxStage(ctx, org, runID, "sandbox-new", "not_triggered"); err != nil || !ok {
		t.Fatalf("MarkSandboxStage not_triggered ok=%v err=%v", ok, err)
	}
	run, err = store.GetRun(ctx, org, runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != assessment.RunCompleted {
		t.Fatalf("not_triggered run state=%s want completed", run.State)
	}

	pending := insertSweepRun(t, store, org, version, "r-mark-pending", "auto", "sandbox_pending",
		`{"stage_states":{"static":"completed","sandbox":"pending"}}`, 1, nil)
	if ok, err := store.MarkSandboxStage(ctx, org, pending, "sandbox-new", "deferred"); err != nil || ok {
		t.Fatalf("non-terminal run marked: ok=%v err=%v", ok, err)
	}

	// execution_details 没有 stage_states 时也要能写入沙箱阶段。
	bare := insertSweepRun(t, store, org, version, "r-mark-bare", "auto", "inconclusive", `{}`, 1, ptrTime(time.Now()))
	if ok, err := store.MarkSandboxStage(ctx, org, bare, "sandbox-new", "deferred"); err != nil || !ok {
		t.Fatalf("bare run mark ok=%v err=%v", ok, err)
	}
	bareRun, err := store.GetRun(ctx, org, bare)
	if err != nil {
		t.Fatal(err)
	}
	bareStates, _ := bareRun.ExecutionDetails["stage_states"].(map[string]any)
	if bareStates["sandbox"] != "deferred" || bareRun.State != assessment.RunInconclusive {
		t.Fatalf("bare run details=%+v state=%s", bareRun.ExecutionDetails, bareRun.State)
	}
}

func TestSweeperCancelNonManualSandboxTasksFinalizesRuns(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)
	autoRun := insertSweepRun(t, store, org, version, "r-auto", "auto", "sandbox_pending",
		`{"stage_states":{"static":"completed","sandbox":"pending"}}`, 1, nil)
	manualRun := insertSweepRun(t, store, org, version, "r-manual", "manual", "sandbox_pending",
		`{"stage_states":{"static":"completed","sandbox":"pending"}}`, 1, nil)
	var autoTask, manualTask string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin,state)
VALUES($1,$2,'h1','sandbox-1','auto','queued') RETURNING id`, org, autoRun).Scan(&autoTask); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `
INSERT INTO sandbox_tasks(organization_id,assessment_run_id,content_hash,policy_revision,origin,state)
VALUES($1,$2,'h1','sandbox-1','manual','queued') RETURNING id`, org, manualRun).Scan(&manualTask); err != nil {
		t.Fatal(err)
	}

	cancelled, err := store.CancelNonManualSandboxTasks(ctx, org)
	if err != nil || len(cancelled) != 1 {
		t.Fatalf("cancelled=%d err=%v", len(cancelled), err)
	}
	if cancelled[0].ID != autoTask {
		t.Fatalf("cancelled task=%s want %s", cancelled[0].ID, autoTask)
	}
	autoState, _ := store.RunState(ctx, org, autoRun)
	if autoState != assessment.RunCompleted {
		t.Fatalf("auto run state=%s want completed", autoState)
	}
	var autoTaskState, manualTaskState string
	if err := store.pool.QueryRow(ctx, `SELECT state FROM sandbox_tasks WHERE id=$1`, autoTask).Scan(&autoTaskState); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `SELECT state FROM sandbox_tasks WHERE id=$1`, manualTask).Scan(&manualTaskState); err != nil {
		t.Fatal(err)
	}
	if autoTaskState != "cancelled" || manualTaskState != "queued" {
		t.Fatalf("auto=%s manual=%s", autoTaskState, manualTaskState)
	}
	if manualState, _ := store.RunState(ctx, org, manualRun); manualState != assessment.RunSandboxPending {
		t.Fatalf("manual run state=%s", manualState)
	}
}

// TestListAutoAssessmentCandidatesTreatsAnyCurrentPolicyRunAsAssessed 验证
// failed/cancelled run（CreateAutoRun 会幂等复用同一行）不再被反复选为候选，
// 新策略版本才重新候选；否则失败版本会永久占用 batch_limit。
func TestListAutoAssessmentCandidatesTreatsAnyCurrentPolicyRunAsAssessed(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)
	completed := ptrTime(time.Now())
	insertSweepRun(t, store, org, version, "r-failed", "auto", "failed", `{"error":"assessment_execution_failed"}`, 1, completed)
	insertSweepRun(t, store, org, version, "r-cancelled", "auto", "cancelled", `{}`, 1, completed)

	candidates, err := store.ListAutoAssessmentCandidates(ctx, org, "policy-1", 10)
	if err != nil {
		t.Fatalf("ListAutoAssessmentCandidates: %v", err)
	}
	if len(candidates) != 0 {
		t.Fatalf("failed/cancelled run at current policy must not be a candidate: %v", candidates)
	}

	candidates, err = store.ListAutoAssessmentCandidates(ctx, org, "policy-2", 10)
	if err != nil {
		t.Fatalf("ListAutoAssessmentCandidates(new policy): %v", err)
	}
	if len(candidates) != 1 || candidates[0] != version {
		t.Fatalf("new policy revision candidates = %v, want [%s]", candidates, version)
	}
}

// TestMarkSandboxStageDeferredWritesSingleCoverageFinding 验证 deferred 不是静默
// 状态：写入 run 级覆盖缺口 finding，重复扫描不重复写入，且终态为 partial。
func TestMarkSandboxStageDeferredWritesSingleCoverageFinding(t *testing.T) {
	store, ctx, org, version := newSweepFixture(t)
	completed := ptrTime(time.Now())
	runID := insertSweepRun(t, store, org, version, "r-deferred-gap", "auto", "completed",
		`{"stage_states":{"static":"completed"}}`, 1, completed)

	changed, err := store.MarkSandboxStage(ctx, org, runID, "sandbox-current", "deferred")
	if err != nil || !changed {
		t.Fatalf("MarkSandboxStage deferred: changed=%v err=%v", changed, err)
	}
	// 重复扫描（同阶段、同策略版本）不应产生第二条 finding。
	if _, err := store.MarkSandboxStage(ctx, org, runID, "sandbox-current", "deferred"); err != nil {
		t.Fatalf("MarkSandboxStage deferred repeat: %v", err)
	}

	var count int
	if err := store.pool.QueryRow(ctx, `
SELECT count(*) FROM findings
WHERE organization_id=$1 AND assessment_run_id=$2 AND detector='sandbox' AND category='coverage.sandbox_deferred'`,
		org, runID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("coverage.sandbox_deferred findings = %d, want 1", count)
	}
	var severity, contentHash string
	if err := store.pool.QueryRow(ctx, `
SELECT severity, content_hash FROM findings
WHERE assessment_run_id=$1 AND category='coverage.sandbox_deferred'`, runID).Scan(&severity, &contentHash); err != nil {
		t.Fatal(err)
	}
	if severity != "low" || contentHash != "h1" {
		t.Fatalf("deferred finding severity=%q content_hash=%q, want low/h1", severity, contentHash)
	}
	run, err := store.GetRun(ctx, org, runID)
	if err != nil || run.State != assessment.RunPartial {
		t.Fatalf("deferred run=%+v err=%v, want partial", run, err)
	}
}
