package rollout

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeStore 补全 AutoAdvanceStore：候选只含 active + auto_advance + 已 start
// 且窗口已开始的计划；计数口径与 postgres 实现保持一致。

func (f *fakeStore) ListAutoAdvanceRollouts(_ context.Context, now time.Time, limit int) ([]AutoAdvanceCandidate, error) {
	out := []AutoAdvanceCandidate{}
	for _, r := range f.rollouts {
		if r.Status != inventory.RolloutActive || !r.AutoAdvance || r.StartedAt == nil {
			continue
		}
		if r.WindowStart != nil && now.Before(*r.WindowStart) {
			continue
		}
		out = append(out, AutoAdvanceCandidate{OrgID: "org-1", RolloutID: r.ID})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RolloutID < out[j].RolloutID })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeStore) RolloutTargetCounts(_ context.Context, _, rolloutID string) (int, int, error) {
	failed, finished := 0, 0
	for _, t := range f.targets {
		if t.RolloutID != rolloutID {
			continue
		}
		switch t.Status {
		case inventory.RolloutTargetFailed:
			failed++
			finished++
		case inventory.RolloutTargetVerified, inventory.RolloutTargetRolledBack, inventory.RolloutTargetSkipped:
			finished++
		}
	}
	return failed, finished, nil
}

func fixedAutoAdvanceNow() time.Time {
	return time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
}

func nEndpoints(n int) []inventory.Endpoint {
	out := make([]inventory.Endpoint, n)
	for i := range out {
		out[i] = inventory.Endpoint{
			ID: fmt.Sprintf("ep-%d", i+1), Hostname: fmt.Sprintf("host-%d", i+1),
			OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6",
		}
	}
	return out
}

func autoAdvanceInput() CreateInput {
	return CreateInput{
		TargetVersion:    "0.5.0",
		Scope:            inventory.RolloutScope{Type: "group", GroupIDs: []string{"group-1"}},
		Waves:            []WaveSpec{{Percent: 50}, {Percent: 50}},
		FailureThreshold: 0.1,
		AutoAdvance:      true,
		RollbackVersion:  "0.4.6",
	}
}

func newAutoAdvanceService(store Store, now time.Time, interval time.Duration) *Service {
	return NewService(store, testLoader(),
		WithClock(func() time.Time { return now }),
		WithAutoAdvanceInterval(interval),
	)
}

func startAutoRollout(t *testing.T, svc *Service, in CreateInput) inventory.AgentRollout {
	t.Helper()
	ctx := context.Background()
	created, err := svc.Create(ctx, "org-1", "admin", in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	started, err := svc.Start(ctx, "org-1", created.Rollout.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return started
}

// setWaveTargetStatuses 直接改写 fake store 中某一波 target 的状态和
// updated_at，模拟 Agent 结果回写后的终态。
func setWaveTargetStatuses(t *testing.T, store *fakeStore, rolloutID string, seq int, updatedAt time.Time, statuses ...inventory.RolloutTargetStatus) []inventory.RolloutTarget {
	t.Helper()
	ctx := context.Background()
	waves, err := store.ListRolloutWaves(ctx, "org-1", rolloutID)
	if err != nil {
		t.Fatalf("ListRolloutWaves: %v", err)
	}
	var waveID string
	for _, w := range waves {
		if w.Seq == seq {
			waveID = w.ID
		}
	}
	if waveID == "" {
		t.Fatalf("找不到波次 %d", seq)
	}
	targets, _, err := store.ListRolloutTargets(ctx, "org-1", rolloutID, inventory.RolloutTargetFilter{WaveID: waveID})
	if err != nil {
		t.Fatalf("ListRolloutTargets: %v", err)
	}
	if len(statuses) > len(targets) {
		t.Fatalf("波次 %d 只有 %d 个 target，收到 %d 个状态", seq, len(targets), len(statuses))
	}
	for i, status := range statuses {
		target := store.targets[targets[i].ID]
		target.Status = status
		target.UpdatedAt = updatedAt
	}
	return targets
}

func TestFailureRate(t *testing.T) {
	cases := []struct {
		failed, finished int
		want             float64
	}{
		{0, 0, 0},
		{0, 4, 0},
		{1, 4, 0.25},
		{2, 2, 1},
	}
	for _, tc := range cases {
		if got := FailureRate(tc.failed, tc.finished); got != tc.want {
			t.Fatalf("FailureRate(%d,%d) = %v，期望 %v", tc.failed, tc.finished, got, tc.want)
		}
	}
}

func TestListAutoAdvanceReturnsStartedAutoRollouts(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, autoAdvanceInput())

	candidates, err := svc.ListAutoAdvance(context.Background(), now)
	if err != nil {
		t.Fatalf("ListAutoAdvance: %v", err)
	}
	if len(candidates) != 1 || candidates[0].RolloutID != started.ID || candidates[0].OrgID != "org-1" {
		t.Fatalf("候选 = %+v", candidates)
	}

	manualStore := newFakeStore(nEndpoints(2)...)
	manualSvc := newAutoAdvanceService(manualStore, now, 30*time.Second)
	manual := autoAdvanceInput()
	manual.AutoAdvance = false
	startAutoRollout(t, manualSvc, manual)
	candidates, err = manualSvc.ListAutoAdvance(context.Background(), now)
	if err != nil {
		t.Fatalf("ListAutoAdvance: %v", err)
	}
	if len(candidates) != 0 {
		t.Fatalf("非 auto_advance 计划不得进入候选: %+v", candidates)
	}
}

func TestAutoAdvanceWaitsForActiveWaveToFinish(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, autoAdvanceInput())

	res, err := svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if res.Advanced || res.Paused || res.Completed {
		t.Fatalf("当前波未结束不得推进: %+v", res)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", started.ID)
	if activeWave(waves) == nil || activeWave(waves).Seq != 1 {
		t.Fatalf("波次状态被意外修改: %+v", waves)
	}
}

func TestAutoAdvancePromotesNextWaveAfterDwell(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, autoAdvanceInput())
	setWaveTargetStatuses(t, store, started.ID, 1, now.Add(-time.Minute), inventory.RolloutTargetVerified)

	res, err := svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if !res.Advanced || res.Paused || res.Completed || res.PromotedWave != 2 {
		t.Fatalf("结果 = %+v", res)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", started.ID)
	current := activeWave(waves)
	if current == nil || current.Seq != 2 {
		t.Fatalf("第二波未激活: %+v", waves)
	}
}

func TestAutoAdvanceWaitsForDwellInterval(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, autoAdvanceInput())
	targets := setWaveTargetStatuses(t, store, started.ID, 1, now.Add(-10*time.Second), inventory.RolloutTargetVerified)

	res, err := svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if res.Advanced {
		t.Fatalf("停留不足 30s 不得推进: %+v", res)
	}

	store.targets[targets[0].ID].UpdatedAt = now.Add(-31 * time.Second)
	res, err = svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if !res.Advanced || res.PromotedWave != 2 {
		t.Fatalf("停留足够后应推进: %+v", res)
	}
}

func TestAutoAdvancePausesWhenFailureRateExceedsThreshold(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(4)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, autoAdvanceInput())
	// 1/2 = 0.5 > 0.1；严格“超过”阈值。
	setWaveTargetStatuses(t, store, started.ID, 1, now,
		inventory.RolloutTargetFailed, inventory.RolloutTargetVerified)

	res, err := svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if !res.Paused || res.PauseReason != PauseReasonFailureRate || res.Advanced {
		t.Fatalf("结果 = %+v", res)
	}
	if res.Failed != 1 || res.Finished != 2 || res.FailureRate != 0.5 {
		t.Fatalf("失败率统计 = failed %d finished %d rate %v", res.Failed, res.Finished, res.FailureRate)
	}
	rollout, _ := store.GetRollout(context.Background(), "org-1", started.ID)
	if rollout.Status != inventory.RolloutPaused || rollout.PauseReason != PauseReasonFailureRate {
		t.Fatalf("计划未暂停: %+v", rollout)
	}
}

func TestAutoAdvanceDoesNotPauseAtExactThreshold(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(4)...)
	in := autoAdvanceInput()
	in.FailureThreshold = 0.5
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, in)
	// 1/2 = 0.5，恰好等于阈值，不暂停。
	setWaveTargetStatuses(t, store, started.ID, 1, now.Add(-time.Minute),
		inventory.RolloutTargetFailed, inventory.RolloutTargetVerified)

	res, err := svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if res.Paused {
		t.Fatalf("等于阈值不得暂停: %+v", res)
	}
	if !res.Advanced || res.PromotedWave != 2 {
		t.Fatalf("未暂停且波次已结束应推进: %+v", res)
	}
}

func TestAutoAdvanceDoesNotPauseWithoutFinishedTargets(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	in := autoAdvanceInput()
	in.FailureThreshold = 0
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, in)

	res, err := svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if res.Paused || res.Finished != 0 || res.FailureRate != 0 {
		t.Fatalf("没有已结束 target 时不得按失败率暂停: %+v", res)
	}
}

func TestAutoAdvancePausesOnceWhenWindowElapsed(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	start := now.Add(-2 * time.Hour)
	end := now.Add(-time.Hour)
	in := autoAdvanceInput()
	in.WindowStart, in.WindowEnd = &start, &end
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, in)

	res, err := svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if !res.Paused || res.PauseReason != PauseReasonWindowElapsed {
		t.Fatalf("结果 = %+v", res)
	}
	rollout, _ := store.GetRollout(context.Background(), "org-1", started.ID)
	if rollout.Status != inventory.RolloutPaused || rollout.PauseReason != PauseReasonWindowElapsed {
		t.Fatalf("计划未暂停: %+v", rollout)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", started.ID)
	if pausedWave(waves) == nil || pausedWave(waves).Seq != 1 {
		t.Fatalf("active 波次未置 paused: %+v", waves)
	}

	// 重复扫描（含并发竞争失败方）必须得到 no-op，不再写第二次暂停。
	res, err = svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("重复 AutoAdvance: %v", err)
	}
	if res.Paused || res.Advanced || res.Completed {
		t.Fatalf("重复调用应为 no-op: %+v", res)
	}
}

func TestAutoAdvanceWaitsForWindowStart(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	start := now.Add(time.Hour)
	end := now.Add(2 * time.Hour)
	in := autoAdvanceInput()
	in.WindowStart, in.WindowEnd = &start, &end
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, in)
	setWaveTargetStatuses(t, store, started.ID, 1, now.Add(-time.Minute), inventory.RolloutTargetVerified)

	res, err := svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if res.Advanced || res.Paused {
		t.Fatalf("窗口未开始不得推进或暂停: %+v", res)
	}
}

func TestAutoAdvanceCompletesAfterLastWave(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(1)...)
	in := autoAdvanceInput()
	in.Waves = []WaveSpec{{Percent: 100}}
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, in)
	setWaveTargetStatuses(t, store, started.ID, 1, now.Add(-time.Minute), inventory.RolloutTargetVerified)

	res, err := svc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if !res.Completed || res.Paused {
		t.Fatalf("结果 = %+v", res)
	}
	rollout, _ := store.GetRollout(context.Background(), "org-1", started.ID)
	if rollout.Status != inventory.RolloutCompleted {
		t.Fatalf("计划未完成: %+v", rollout)
	}
}

// conflictApplyStore 始终返回状态冲突，模拟另一个 Worker 已抢先完成迁移。
type conflictApplyStore struct{ *fakeStore }

func (conflictApplyStore) ApplyRolloutTransition(context.Context, string, inventory.RolloutTransition) error {
	return inventory.ErrRolloutStateConflict
}

func TestAutoAdvanceTreatsStateConflictAsNoop(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	started := startAutoRollout(t, svc, autoAdvanceInput())
	setWaveTargetStatuses(t, store, started.ID, 1, now.Add(-time.Minute), inventory.RolloutTargetVerified)

	conflictSvc := newAutoAdvanceService(conflictApplyStore{store}, now, 30*time.Second)
	res, err := conflictSvc.AutoAdvance(context.Background(), "org-1", started.ID)
	if err != nil {
		t.Fatalf("状态冲突必须按 no-op 处理: %v", err)
	}
	if res.Advanced || res.Paused || res.Completed {
		t.Fatalf("并发失败方不得报告推进: %+v", res)
	}
	// 原始 store 状态未被改写，仍在第一波。
	rollout, _ := store.GetRollout(context.Background(), "org-1", started.ID)
	if rollout.Status != inventory.RolloutActive {
		t.Fatalf("计划状态被意外改写: %+v", rollout)
	}
}

func TestAutoAdvanceUnavailableWithoutStore(t *testing.T) {
	svc := NewService(newFakeStore(), testLoader(),
		WithClock(func() time.Time { return fixedAutoAdvanceNow() }),
		WithAutoAdvanceStore(nil))
	if _, err := svc.ListAutoAdvance(context.Background(), fixedAutoAdvanceNow()); !errors.Is(err, ErrAutoAdvanceUnavailable) {
		t.Fatalf("err = %v，期望 ErrAutoAdvanceUnavailable", err)
	}
	if _, err := svc.AutoAdvance(context.Background(), "org-1", "rollout-1"); !errors.Is(err, ErrAutoAdvanceUnavailable) {
		t.Fatalf("err = %v，期望 ErrAutoAdvanceUnavailable", err)
	}
}

// newBackfillFixture 构造“波次已激活但物化失败/未执行”的现场：active 波中
// pending target 没有 action，模拟 Start/Promote 提交后物化失败。
func newBackfillFixture(t *testing.T) (*Service, *fakeStore, inventory.AgentRollout) {
	t.Helper()
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	created, err := svc.Create(context.Background(), "org-1", "admin", autoAdvanceInput())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	activateFirstWaveWithoutMaterialize(t, store, created.Rollout.ID)
	if len(store.actions) != 0 {
		t.Fatalf("前置条件：不应已有 action，实际 %d", len(store.actions))
	}
	return svc, store, created.Rollout
}

func TestAutoAdvanceBackfillsMissingActions(t *testing.T) {
	svc, store, rollout := newBackfillFixture(t)

	res, err := svc.AutoAdvance(context.Background(), "org-1", rollout.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if res.Advanced || res.Paused || res.Completed {
		t.Fatalf("补物化不得报告推进/暂停: %+v", res)
	}
	assertWaveMaterialized(t, store, rollout.ID, 1)
	if len(store.actions) != 1 {
		t.Fatalf("补物化后 action 数 = %d，期望 1", len(store.actions))
	}
}

func TestAutoAdvanceBackfillIsIdempotent(t *testing.T) {
	svc, store, rollout := newBackfillFixture(t)
	ctx := context.Background()

	if _, err := svc.AutoAdvance(ctx, "org-1", rollout.ID); err != nil {
		t.Fatalf("第一次 AutoAdvance: %v", err)
	}
	afterFirst := len(store.actions)

	res, err := svc.AutoAdvance(ctx, "org-1", rollout.ID)
	if err != nil {
		t.Fatalf("第二次 AutoAdvance: %v", err)
	}
	if res.Advanced || res.Paused || res.Completed {
		t.Fatalf("重复扫描应为 no-op: %+v", res)
	}
	if len(store.actions) != afterFirst {
		t.Fatalf("重复扫描产生新 action: %d -> %d", afterFirst, len(store.actions))
	}
	assertWaveMaterialized(t, store, rollout.ID, 1)
}

func TestAutoAdvanceBackfillErrorIsReturned(t *testing.T) {
	_, store, rollout := newBackfillFixture(t)
	now := fixedAutoAdvanceNow()
	failing := newAutoAdvanceService(actionCreateFailStore{store}, now, 30*time.Second)

	if _, err := failing.AutoAdvance(context.Background(), "org-1", rollout.ID); err == nil {
		t.Fatal("补物化失败必须返回错误，由 Worker 记录 WARN 并继续扫描其他计划")
	}
}
