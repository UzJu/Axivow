package rollout

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestCreateAutoAdvanceStartsImmediately(t *testing.T) {
	now := fixedAutoAdvanceNow()
	svc, store := newTestService(nEndpoints(2)...)
	svc.now = func() time.Time { return now }
	in := testCreateInput()
	in.AutoAdvance = true
	created, err := svc.Create(context.Background(), "org-1", "admin", in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Rollout.StartedAt == nil {
		t.Fatal("auto_advance 计划创建后应自动启动")
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.Rollout.ID)
	if len(waves) != 2 || waves[0].Status != inventory.WaveActive || waves[1].Status != inventory.WavePending {
		t.Fatalf("自动启动后波次 = %+v，期望第 1 波 active 第 2 波 pending", waves)
	}
	if len(store.actions) == 0 {
		t.Fatal("自动启动必须物化第 1 波 upgrade action")
	}

	manualSvc, _ := newTestService(nEndpoints(2)...)
	manualSvc.now = func() time.Time { return now }
	manual, err := manualSvc.Create(context.Background(), "org-1", "admin", testCreateInput())
	if err != nil {
		t.Fatalf("Create 手动计划: %v", err)
	}
	if manual.Rollout.StartedAt != nil {
		t.Fatalf("auto_advance=false 的计划仍应等待管理员显式启动: %+v", manual.Rollout)
	}
}

func TestCreateAutoAdvanceDefersStartUntilWindowOpens(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	start := now.Add(time.Hour)
	in := autoAdvanceInput()
	in.WindowStart = &start
	created, err := svc.Create(context.Background(), "org-1", "admin", in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Rollout.StartedAt != nil {
		t.Fatal("执行窗口未开始时不应提前启动计划")
	}
	candidates, err := svc.ListAutoAdvance(context.Background(), now)
	if err != nil {
		t.Fatalf("ListAutoAdvance: %v", err)
	}
	if len(candidates) != 0 {
		t.Fatalf("窗口未开始的计划不得进入候选: %+v", candidates)
	}

	later := newAutoAdvanceService(store, start.Add(time.Minute), 30*time.Second)
	candidates, err = later.ListAutoAdvance(context.Background(), start.Add(time.Minute))
	if err != nil || len(candidates) != 1 || candidates[0].RolloutID != created.Rollout.ID {
		t.Fatalf("窗口开始后应进入候选: %+v, err = %v", candidates, err)
	}
	res, err := later.AutoAdvance(context.Background(), "org-1", created.Rollout.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if !res.Started || res.Advanced || res.Paused {
		t.Fatalf("结果 = %+v，期望 Worker 自动启动", res)
	}
	rollout, _ := store.GetRollout(context.Background(), "org-1", created.Rollout.ID)
	if rollout.StartedAt == nil {
		t.Fatal("窗口开始后 Worker 未写入 started_at")
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.Rollout.ID)
	if activeWave(waves) == nil || activeWave(waves).Seq != 1 {
		t.Fatalf("第一波未激活: %+v", waves)
	}
	if len(store.actions) == 0 {
		t.Fatal("自动启动必须物化第 1 波 upgrade action")
	}
}

// workerWinsStartStore 模拟 Worker 在 Create 持久化后、Service.Start 前抢先
// 启动了同一计划：CAS 返回状态冲突，但计划实际已是 started 状态。
type workerWinsStartStore struct{ *fakeStore }

func (w workerWinsStartStore) ApplyRolloutTransition(_ context.Context, _ string, tr inventory.RolloutTransition) error {
	r := w.rollouts[tr.RolloutID]
	r.StartedAt = tr.StartedAt
	for _, wt := range tr.Waves {
		wave := w.waves[wt.WaveID]
		wave.Status = wt.To
		wave.StartedAt = wt.StartedAt
	}
	return inventory.ErrRolloutStateConflict
}

func TestCreateAutoAdvanceTreatsConcurrentWorkerStartAsSuccess(t *testing.T) {
	now := fixedAutoAdvanceNow()
	base := newFakeStore(nEndpoints(2)...)
	svc := NewService(workerWinsStartStore{base}, testLoader(), WithClock(func() time.Time { return now }))
	in := testCreateInput()
	in.AutoAdvance = true
	created, err := svc.Create(context.Background(), "org-1", "admin", in)
	if err != nil {
		t.Fatalf("Worker 并发启动时创建仍应成功: %v", err)
	}
	if created.Rollout.ID == "" || created.Rollout.StartedAt == nil {
		t.Fatalf("创建结果应回读到已启动计划: %+v", created.Rollout)
	}
}

func TestCreateAutoAdvanceMaterializeFailureStillSucceeds(t *testing.T) {
	now := fixedAutoAdvanceNow()
	base := newFakeStore(nEndpoints(2)...)
	failing := NewService(actionCreateFailStore{base}, testLoader(), WithClock(func() time.Time { return now }))
	in := testCreateInput()
	in.AutoAdvance = true
	created, err := failing.Create(context.Background(), "org-1", "admin", in)
	if err != nil {
		t.Fatalf("物化失败发生在状态提交后，创建仍应成功交由 Worker 补物化: %v", err)
	}
	if created.Rollout.ID == "" || created.Rollout.StartedAt == nil {
		t.Fatalf("创建结果应回读到已启动计划: %+v", created.Rollout)
	}
	waves, _ := base.ListRolloutWaves(context.Background(), "org-1", created.Rollout.ID)
	if len(waves) == 0 || waves[0].Status != inventory.WaveActive {
		t.Fatalf("第一波应已激活: %+v", waves)
	}
}

func TestCreateAutoAdvanceExpiredWindowDoesNotStart(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	start := now.Add(-2 * time.Hour)
	end := now.Add(-time.Hour)
	in := autoAdvanceInput()
	in.WindowStart, in.WindowEnd = &start, &end
	created, err := svc.Create(context.Background(), "org-1", "admin", in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Rollout.StartedAt != nil {
		t.Fatal("窗口已结束的自动计划不得在创建时启动")
	}
	res, err := svc.AutoAdvance(context.Background(), "org-1", created.Rollout.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if !res.Paused || res.PauseReason != PauseReasonWindowElapsed || res.Started {
		t.Fatalf("过期窗口应由 Worker 暂停而不是启动: %+v", res)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.Rollout.ID)
	if activeWave(waves) != nil || pausedWave(waves) != nil {
		t.Fatalf("未启动计划不应激活或暂停波次: %+v", waves)
	}
}

func TestAutoAdvanceStartMaterializeFailureStillReportsStarted(t *testing.T) {
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	start := now.Add(time.Hour)
	in := autoAdvanceInput()
	in.WindowStart = &start
	created, err := svc.Create(context.Background(), "org-1", "admin", in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	later := start.Add(time.Minute)
	failing := newAutoAdvanceService(actionCreateFailStore{store}, later, 30*time.Second)
	res, err := failing.AutoAdvance(context.Background(), "org-1", created.Rollout.ID)
	if err != nil {
		t.Fatalf("物化失败不应阻止报告已启动: %v", err)
	}
	if !res.Started {
		t.Fatalf("状态已提交时应报告 Started: %+v", res)
	}
	rollout, _ := store.GetRollout(context.Background(), "org-1", created.Rollout.ID)
	if rollout.StartedAt == nil {
		t.Fatal("started_at 未写入")
	}
}

// pauseRaceStore 模拟未启动计划在 Pause 提交前被并发 Start 写入 started_at。
type pauseRaceStore struct{ *fakeStore }

func (s pauseRaceStore) ApplyRolloutTransition(ctx context.Context, orgID string, tr inventory.RolloutTransition) error {
	if tr.To == inventory.RolloutPaused && tr.RequireStartedAtNil {
		started := fixedAutoAdvanceNow()
		s.rollouts[tr.RolloutID].StartedAt = &started
	}
	return s.fakeStore.ApplyRolloutTransition(ctx, orgID, tr)
}

func TestPauseUnstartedRolloutRejectsConcurrentStart(t *testing.T) {
	now := fixedAutoAdvanceNow()
	base := newFakeStore(nEndpoints(2)...)
	svc := NewService(pauseRaceStore{base}, testLoader(), WithClock(func() time.Time { return now }))
	created, err := svc.Create(context.Background(), "org-1", "admin", testCreateInput())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Pause(context.Background(), "org-1", created.Rollout.ID, "manual"); !errors.Is(err, inventory.ErrRolloutStateConflict) {
		t.Fatalf("并发启动后暂停应返回状态冲突，得到 %v", err)
	}
	rollout, _ := base.GetRollout(context.Background(), "org-1", created.Rollout.ID)
	if rollout.Status != inventory.RolloutActive {
		t.Fatalf("计划不应被置为 paused: %+v", rollout)
	}
}
