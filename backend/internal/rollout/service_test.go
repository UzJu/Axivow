package rollout

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func testLoader() ReleaseLoader {
	return func() ([]inventory.AgentRelease, error) {
		return []inventory.AgentRelease{
			{Version: "0.5.0", OS: "darwin", Arch: "arm64", MinSourceVersion: "0.4.6"},
			{Version: "0.4.6", OS: "darwin", Arch: "arm64", MinSourceVersion: ""},
		}, nil
	}
}

func testCreateInput() CreateInput {
	return CreateInput{
		TargetVersion:    "0.5.0",
		Scope:            inventory.RolloutScope{Type: "group", GroupIDs: []string{"group-1"}},
		Waves:            []WaveSpec{{Percent: 50}, {Percent: 50}},
		FailureThreshold: 0.1,
		RollbackVersion:  "0.4.6",
	}
}

func newTestService(endpoints ...inventory.Endpoint) (*Service, *fakeStore) {
	store := newFakeStore(endpoints...)
	return NewService(store, testLoader(), WithClock(func() time.Time {
		return time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	})), store
}

func twoEndpoints() []inventory.Endpoint {
	return []inventory.Endpoint{
		{ID: "ep-1", Hostname: "host-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		{ID: "ep-2", Hostname: "host-2", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
	}
}

func TestCreateRejectsPreflightIssuesWithoutPersisting(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	input := testCreateInput()
	input.TargetVersion = "9.9.9"

	_, err := svc.Create(context.Background(), "org-1", "admin", input)
	var preflightErr *PreflightError
	if !errors.As(err, &preflightErr) {
		t.Fatalf("err = %v，期望 PreflightError", err)
	}
	if preflightErr.Issues[0].Code != IssueReleaseIndexInvalid {
		t.Fatalf("issue = %+v", preflightErr.Issues)
	}
	if store.creates != 0 {
		t.Fatalf("预检失败不得写入计划，creates = %d", store.creates)
	}
}

func TestCreateDryRunReturnsPreviewWithoutPersisting(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	input := testCreateInput()
	input.DryRun = true

	result, err := svc.Create(context.Background(), "org-1", "admin", input)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if store.creates != 0 {
		t.Fatal("dry_run 不得写入计划")
	}
	if result.Preview.Summary.TotalEndpoints != 2 {
		t.Fatalf("预览总数 = %d", result.Preview.Summary.TotalEndpoints)
	}
	if len(result.Preview.Waves) != 2 || len(result.Preview.Waves[0].Targets) != 1 {
		t.Fatalf("预览波次不正确: %+v", result.Preview.Waves)
	}
}

func TestCreatePersistsRolloutWithWavesAndTargets(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	result, err := svc.Create(context.Background(), "org-1", "admin", testCreateInput())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if result.Rollout.ID == "" || result.Rollout.TargetVersion != "0.5.0" {
		t.Fatalf("创建结果 = %+v", result.Rollout)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", result.Rollout.ID)
	if len(waves) != 2 {
		t.Fatalf("波次数量 = %d", len(waves))
	}
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", result.Rollout.ID, inventory.RolloutTargetFilter{})
	if len(targets) != 2 {
		t.Fatalf("target 数量 = %d", len(targets))
	}
}

func createRollout(t *testing.T, svc *Service) inventory.AgentRollout {
	t.Helper()
	result, err := svc.Create(context.Background(), "org-1", "admin", testCreateInput())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return result.Rollout
}

func TestStartActivatesFirstWaveOnlyOnce(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)

	started, err := svc.Start(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if started.StartedAt == nil {
		t.Fatal("started_at 未写入")
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	if waves[0].Status != inventory.WaveActive || waves[1].Status != inventory.WavePending {
		t.Fatalf("波次状态 = %s, %s", waves[0].Status, waves[1].Status)
	}
	if _, err := svc.Start(context.Background(), "org-1", created.ID); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("重复 Start 应返回 ErrInvalidTransition，得到 %v", err)
	}
}

func TestPromoteRequiresFinishedWaveThenCompletesLastWave(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if _, err := svc.Promote(context.Background(), "org-1", created.ID); !errors.Is(err, ErrWaveNotFinished) {
		t.Fatalf("未完成波次应拒绝推进，得到 %v", err)
	}

	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	mark := inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targets[0].ID, From: inventory.RolloutTargetOffered, To: inventory.RolloutTargetSkipped}},
	}
	if err := store.ApplyRolloutTransition(context.Background(), "org-1", mark); err != nil {
		t.Fatalf("标记首波完成: %v", err)
	}
	promoted, err := svc.Promote(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("Promote: %v", err)
	}
	waves, _ = store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	if waves[0].Status != inventory.WaveCompleted || waves[1].Status != inventory.WaveActive {
		t.Fatalf("推进后波次 = %s, %s", waves[0].Status, waves[1].Status)
	}

	targets, _, _ = store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[1].ID})
	if err := store.ApplyRolloutTransition(context.Background(), "org-1", inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targets[0].ID, From: inventory.RolloutTargetOffered, To: inventory.RolloutTargetSkipped}},
	}); err != nil {
		t.Fatalf("标记末波完成: %v", err)
	}
	final, err := svc.Promote(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("末波 Promote: %v", err)
	}
	if final.Status != inventory.RolloutCompleted || final.CompletedAt == nil {
		t.Fatalf("末波推进后应 completed，得到 %+v", final)
	}
	_ = promoted
}

func TestPauseAndResume(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	paused, err := svc.Pause(context.Background(), "org-1", created.ID, "变更窗口")
	if err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if paused.Status != inventory.RolloutPaused || paused.PauseReason != "变更窗口" {
		t.Fatalf("暂停结果 = %+v", paused)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	if waves[0].Status != inventory.WavePaused {
		t.Fatalf("波次状态 = %s，期望 paused", waves[0].Status)
	}
	resumed, err := svc.Resume(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if resumed.Status != inventory.RolloutActive || resumed.PauseReason != "" {
		t.Fatalf("恢复结果 = %+v", resumed)
	}
}

func TestPauseRequiresReason(t *testing.T) {
	svc, _ := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := svc.Pause(context.Background(), "org-1", created.ID, "  "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("空 reason 应返回 ErrInvalidInput，得到 %v", err)
	}
}

func TestAbortSkipsPendingAndUndeliveredOfferedTargets(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	aborted, err := svc.Abort(context.Background(), "org-1", created.ID, "取消发布")
	if err != nil {
		t.Fatalf("Abort: %v", err)
	}
	if aborted.Status != inventory.RolloutAborted {
		t.Fatalf("中止后状态 = %s", aborted.Status)
	}
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{})
	for _, target := range targets {
		// pending target 和从未投递的 offered target 都在中止时置 skipped，
		// 释放端点占用；只有真正投递过的 offer 才保持运行。
		if target.Status != inventory.RolloutTargetSkipped {
			t.Fatalf("中止后 target 应为 skipped，得到 %+v", target)
		}
	}
}

// 已投递但尚未开始的 offered target 在中止时同样置 skipped，并记录中止原因；
// 只有已进入执行阶段（acknowledged 及以上）的 target 才保持运行。
func TestAbortSkipsDeliveredOfferedTargets(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	target, err := store.GetRolloutTarget(context.Background(), "org-1", created.ID, "ep-1")
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	delivered := time.Date(2026, 11, 22, 12, 0, 30, 0, time.UTC)
	for key, action := range store.actions {
		if action.ID == target.ActionID {
			action.DeliveredAt = &delivered
			store.actions[key] = action
		}
	}

	if _, err := svc.Abort(context.Background(), "org-1", created.ID, "取消发布"); err != nil {
		t.Fatalf("Abort: %v", err)
	}
	got, err := store.GetRolloutTarget(context.Background(), "org-1", created.ID, "ep-1")
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	if got.Status != inventory.RolloutTargetSkipped {
		t.Fatalf("已投递未执行的 offered target 应置 skipped，得到 %s", got.Status)
	}
	if got.ErrorCode != "rollout_aborted" || got.ErrorDetail != "取消发布" {
		t.Fatalf("中止原因未记录: %+v", got)
	}
	if _, active := store.active["ep-1"]; active {
		t.Fatal("中止后端点活动占用未释放")
	}
}

func TestConfirmTargetVerifiedRequiresRestartedAndMatchingVersion(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	targetID := targets[0].ID
	// Start 已物化第一波，target 处于 offered。

	// offered 状态不得直接 verified。
	if err := svc.ConfirmTargetVerified(context.Background(), "org-1", created.ID, targets[0].EndpointID, "0.5.0"); !errors.Is(err, ErrTargetNotRestarted) {
		t.Fatalf("非 restarted 应拒绝，得到 %v", err)
	}

	if err := store.ApplyRolloutTransition(context.Background(), "org-1", inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targetID, From: inventory.RolloutTargetOffered, To: inventory.RolloutTargetRestarted}},
	}); err != nil {
		t.Fatalf("restarted: %v", err)
	}
	// restarted 但心跳版本不符也不得 verified。
	if err := svc.ConfirmTargetVerified(context.Background(), "org-1", created.ID, targets[0].EndpointID, "0.4.6"); !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("版本不符应拒绝，得到 %v", err)
	}
	// 心跳上报 "v0.5.0" 与目标 "0.5.0" 归一化后相等，应确认成功。
	if err := svc.ConfirmTargetVerified(context.Background(), "org-1", created.ID, targets[0].EndpointID, "v0.5.0"); err != nil {
		t.Fatalf("ConfirmTargetVerified: %v", err)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, targets[0].EndpointID)
	if got.Status != inventory.RolloutTargetVerified || got.VerifiedAt == nil {
		t.Fatalf("verified 结果 = %+v", got)
	}
}

func TestRecordTargetResultMapsOutcomes(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	if err := store.ApplyRolloutTransition(context.Background(), "org-1", inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targets[0].ID, From: inventory.RolloutTargetOffered, To: inventory.RolloutTargetApplying}},
	}); err != nil {
		t.Fatalf("applying: %v", err)
	}

	if err := svc.RecordTargetResult(context.Background(), "org-1", created.ID, targets[0].EndpointID,
		OutcomeSucceeded, "restarting", "", ""); err != nil {
		t.Fatalf("RecordTargetResult: %v", err)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, targets[0].EndpointID)
	if got.Status != inventory.RolloutTargetRestarted {
		t.Fatalf("SUCCEEDED 后状态 = %s，期望 restarted", got.Status)
	}
}

// seedUpgradeAction 模拟 Task 5 物化出的 upgrade action。
func seedUpgradeAction(t *testing.T, store *fakeStore, rolloutID, endpointID string) string {
	t.Helper()
	action, err := store.CreateAction(context.Background(), "org-1", runtime.Action{
		Type:           "upgrade",
		TargetType:     "endpoint",
		TargetID:       endpointID,
		Status:         runtime.ActionRequested,
		Reason:         "0.5.0",
		IdempotencyKey: "upgrade-rollout-" + rolloutID + "-" + endpointID,
		Parameters:     map[string]string{"rollout_id": rolloutID},
	})
	if err != nil {
		t.Fatalf("CreateAction: %v", err)
	}
	return action.ID
}

func TestMarkTargetOfferedByActionResolvesTarget(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	actionID := seedUpgradeAction(t, store, created.ID, "ep-1")

	marked, err := svc.MarkTargetOffered(context.Background(), "org-1", actionID)
	if err != nil || !marked {
		t.Fatalf("MarkTargetOffered = %v, %v；期望 true", marked, err)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, "ep-1")
	if got.Status != inventory.RolloutTargetOffered || got.ActionID != actionID {
		t.Fatalf("offered 结果 = %+v", got)
	}
	// 重复投递是幂等的：target 已 offered，不再推进。
	marked, err = svc.MarkTargetOffered(context.Background(), "org-1", actionID)
	if err != nil || marked {
		t.Fatalf("重复 MarkTargetOffered = %v, %v；期望 false", marked, err)
	}
	// 不属于升级计划的 action 不报错，只返回 false。
	if marked, err := svc.MarkTargetOffered(context.Background(), "org-1", "missing-action"); err != nil || marked {
		t.Fatalf("未知 action = %v, %v；期望 false, nil", marked, err)
	}
}

func TestRecordTargetResultRolledBackKeepsErrorCode(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// 两个端点分别验证「调用方未提供 → 默认 rolled_back」与「调用方提供 → 保留」。
	// 第一波 target 已由 Start 物化为 offered，第二波仍 pending。
	for _, endpointID := range []string{"ep-1", "ep-2"} {
		target, err := store.GetRolloutTarget(context.Background(), "org-1", created.ID, endpointID)
		if err != nil {
			t.Fatalf("GetRolloutTarget(%s): %v", endpointID, err)
		}
		if err := store.ApplyRolloutTransition(context.Background(), "org-1", inventory.RolloutTransition{
			RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
			Targets: []inventory.TargetTransition{{TargetID: target.ID, From: target.Status, To: inventory.RolloutTargetApplying}},
		}); err != nil {
			t.Fatalf("构造 applying: %v", err)
		}
	}

	store.transitions = nil
	if err := svc.RecordTargetResult(context.Background(), "org-1", created.ID, "ep-1",
		OutcomeRolledBack, "applying", "", "回滚失败"); err != nil {
		t.Fatalf("RecordTargetResult(ep-1): %v", err)
	}
	if len(store.transitions) != 1 || len(store.transitions[0].Targets) != 1 {
		t.Fatalf("迁移记录 = %+v", store.transitions)
	}
	if got := store.transitions[0].Targets[0].ErrorCode; got != "rolled_back" {
		t.Fatalf("未提供 error_code 时应默认 rolled_back，得到 %q", got)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, "ep-1")
	if got.Status != inventory.RolloutTargetRolledBack || got.ErrorCode != "rolled_back" {
		t.Fatalf("rolled_back 落库 = %+v", got)
	}

	store.transitions = nil
	if err := svc.RecordTargetResult(context.Background(), "org-1", created.ID, "ep-2",
		OutcomeRolledBack, "applying", "verify_failed", "校验失败"); err != nil {
		t.Fatalf("RecordTargetResult(ep-2): %v", err)
	}
	if got := store.transitions[0].Targets[0].ErrorCode; got != "verify_failed" {
		t.Fatalf("调用方 error_code 应保留，得到 %q", got)
	}
}

func TestRecordTargetResultByActionAdvancesProgress(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	actionID := seedUpgradeAction(t, store, created.ID, "ep-1")
	if _, err := svc.MarkTargetOffered(context.Background(), "org-1", actionID); err != nil {
		t.Fatalf("MarkTargetOffered: %v", err)
	}

	steps := []struct {
		status string
		stage  string
		want   inventory.RolloutTargetStatus
	}{
		{"acknowledged", "offered", inventory.RolloutTargetAcknowledged},
		{"downloading", "downloading", inventory.RolloutTargetDownloading},
		{"applying", "verifying", inventory.RolloutTargetApplying},
	}
	for _, step := range steps {
		tracked, err := svc.RecordTargetResultByAction(context.Background(), "org-1", actionID,
			TargetProgress{Status: step.status, Stage: step.stage})
		if err != nil || !tracked {
			t.Fatalf("%s = %v, %v；期望 true", step.status, tracked, err)
		}
		got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, "ep-1")
		if got.Status != step.want || got.Stage != step.stage {
			t.Fatalf("%s 后 target = %+v", step.status, got)
		}
	}

	// 乱序的旧报告不倒退状态。
	if tracked, err := svc.RecordTargetResultByAction(context.Background(), "org-1", actionID,
		TargetProgress{Status: "downloading", Stage: "downloading"}); err != nil || tracked {
		t.Fatalf("倒退报告 = %v, %v；期望 false, nil", tracked, err)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, "ep-1")
	if got.Status != inventory.RolloutTargetApplying {
		t.Fatalf("倒退后状态 = %s", got.Status)
	}

	if tracked, err := svc.RecordTargetResultByAction(context.Background(), "org-1", actionID,
		TargetProgress{Status: "restarted", Stage: "applying"}); err != nil || !tracked {
		t.Fatalf("restarted = %v, %v；期望 true", tracked, err)
	}
	got, _ = store.GetRolloutTarget(context.Background(), "org-1", created.ID, "ep-1")
	if got.Status != inventory.RolloutTargetRestarted {
		t.Fatalf("restarted 后状态 = %s", got.Status)
	}

	// restarted 只能由心跳版本确认转 verified；Agent 结果不得再改终态。
	if err := svc.ConfirmTargetVerified(context.Background(), "org-1", created.ID, "ep-1", "0.5.0"); err != nil {
		t.Fatalf("ConfirmTargetVerified: %v", err)
	}
	if tracked, err := svc.RecordTargetResultByAction(context.Background(), "org-1", actionID,
		TargetProgress{Status: "failed", Stage: "applying", ErrorCode: "upgrade_failed"}); err != nil || tracked {
		t.Fatalf("attempt to resurrect verified = %v, %v；期望 false, nil", tracked, err)
	}
	got, _ = store.GetRolloutTarget(context.Background(), "org-1", created.ID, "ep-1")
	if got.Status != inventory.RolloutTargetVerified {
		t.Fatalf("verified 被改写为 %s", got.Status)
	}
}

func TestConfirmTargetVerifiedByEndpointCountsMatchingTargets(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	actionID := seedUpgradeAction(t, store, created.ID, "ep-1")
	if _, err := svc.MarkTargetOffered(context.Background(), "org-1", actionID); err != nil {
		t.Fatalf("MarkTargetOffered: %v", err)
	}
	if _, err := svc.RecordTargetResultByAction(context.Background(), "org-1", actionID,
		TargetProgress{Status: "restarted", Stage: "applying"}); err != nil {
		t.Fatalf("RecordTargetResultByAction: %v", err)
	}

	if count, err := svc.ConfirmTargetVerifiedByEndpoint(context.Background(), "org-1", "ep-1", "0.4.6"); err != nil || count != 0 {
		t.Fatalf("版本不符 = %d, %v；期望 0, nil", count, err)
	}
	if count, err := svc.ConfirmTargetVerifiedByEndpoint(context.Background(), "org-1", "ep-2", "0.5.0"); err != nil || count != 0 {
		t.Fatalf("非 rollout 端点 = %d, %v；期望 0, nil", count, err)
	}
	if count, err := svc.ConfirmTargetVerifiedByEndpoint(context.Background(), "org-1", "ep-1", "0.5.0"); err != nil || count != 1 {
		t.Fatalf("匹配版本 = %d, %v；期望 1, nil", count, err)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, "ep-1")
	if got.Status != inventory.RolloutTargetVerified {
		t.Fatalf("verified 后状态 = %s", got.Status)
	}
	// 已 verified 的目标不再重复计数。
	if count, err := svc.ConfirmTargetVerifiedByEndpoint(context.Background(), "org-1", "ep-1", "0.5.0"); err != nil || count != 0 {
		t.Fatalf("重复确认 = %d, %v；期望 0, nil", count, err)
	}
}

// 暂停原因必须在 target 状态迁移中保留，不能被空 PauseReason 清空。
func TestPauseReasonSurvivesTargetTransition(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := svc.Pause(context.Background(), "org-1", created.ID, "变更窗口"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	actionID := seedUpgradeAction(t, store, created.ID, "ep-1")
	// 直接构造 paused 状态下处于 applying 的 target（模拟暂停前已投递并开始的升级）。
	// Start 已把 ep-1 物化为 offered。
	if err := store.ApplyRolloutTransition(context.Background(), "org-1", inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutPaused, To: inventory.RolloutPaused, PauseReason: "变更窗口",
		Targets: []inventory.TargetTransition{{TargetID: targetIDFor(t, store, created.ID, "ep-1"), From: inventory.RolloutTargetOffered, To: inventory.RolloutTargetApplying}},
	}); err != nil {
		t.Fatalf("构造 applying: %v", err)
	}
	store.transitions = nil

	tracked, err := svc.RecordTargetResultByAction(context.Background(), "org-1", actionID,
		TargetProgress{Status: "failed", Stage: "applying", ErrorCode: "upgrade_failed"})
	if err != nil || !tracked {
		t.Fatalf("RecordTargetResultByAction = %v, %v", tracked, err)
	}
	if len(store.transitions) != 1 {
		t.Fatalf("迁移次数 = %d", len(store.transitions))
	}
	if got := store.transitions[0].PauseReason; got != "变更窗口" {
		t.Fatalf("target 迁移丢失 pause_reason：%q", got)
	}
	rollout, _ := store.GetRollout(context.Background(), "org-1", created.ID)
	if rollout.Status != inventory.RolloutPaused || rollout.PauseReason != "变更窗口" {
		t.Fatalf("暂停原因被覆盖：%+v", rollout)
	}
}

func targetIDFor(t *testing.T, store *fakeStore, rolloutID, endpointID string) string {
	t.Helper()
	target, err := store.GetRolloutTarget(context.Background(), "org-1", rolloutID, endpointID)
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	return target.ID
}
