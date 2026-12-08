package rollout

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func reconcileFixture(t *testing.T) (*Service, *fakeStore, inventory.AgentRollout) {
	t.Helper()
	now := fixedAutoAdvanceNow()
	store := newFakeStore(twoEndpoints()...)
	svc := NewService(store, testLoader(),
		WithClock(func() time.Time { return now }),
		WithUpgradeOfferTTL(time.Hour),
	)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	return svc, store, created
}

func offeredTarget(t *testing.T, store *fakeStore, rolloutID string) inventory.RolloutTarget {
	t.Helper()
	targets, _, err := store.ListRolloutTargets(context.Background(), "org-1", rolloutID, inventory.RolloutTargetFilter{})
	if err != nil {
		t.Fatalf("ListRolloutTargets: %v", err)
	}
	for _, target := range targets {
		if target.Status == inventory.RolloutTargetOffered {
			return target
		}
	}
	t.Fatalf("找不到 offered target: %+v", targets)
	return inventory.RolloutTarget{}
}

func TestReconcileSkipsStaleOfferedTarget(t *testing.T) {
	svc, store, created := reconcileFixture(t)
	target := offeredTarget(t, store, created.ID)
	stale := fixedAutoAdvanceNow().Add(-2 * time.Hour)
	store.targets[target.ID].OfferedAt = &stale

	skipped, err := svc.ReconcileOfferedTargets(context.Background(), fixedAutoAdvanceNow())
	if err != nil {
		t.Fatalf("ReconcileOfferedTargets: %v", err)
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d，期望 1", skipped)
	}
	got, err := store.GetRolloutTarget(context.Background(), "org-1", created.ID, target.EndpointID)
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	if got.Status != inventory.RolloutTargetSkipped {
		t.Fatalf("过期 offered target 未收敛为 skipped: %+v", got)
	}
	// 重复扫描幂等。
	again, err := svc.ReconcileOfferedTargets(context.Background(), fixedAutoAdvanceNow())
	if err != nil || again != 0 {
		t.Fatalf("重复收敛 = %d, %v；期望 0, nil", again, err)
	}
}

func TestReconcileSkipsOfferedTargetOfTerminalPlan(t *testing.T) {
	svc, store, created := reconcileFixture(t)
	store.rollouts[created.ID].Status = inventory.RolloutCompleted

	skipped, err := svc.ReconcileOfferedTargets(context.Background(), fixedAutoAdvanceNow())
	if err != nil {
		t.Fatalf("ReconcileOfferedTargets: %v", err)
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d，期望 1", skipped)
	}
	got, err := store.GetRolloutTarget(context.Background(), "org-1", created.ID, "ep-1")
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	if got.Status != inventory.RolloutTargetSkipped {
		t.Fatalf("终态计划的 offered target 未收敛为 skipped: %+v", got)
	}
}

func TestReconcileLeavesFreshOfferedTargetUntouched(t *testing.T) {
	svc, store, created := reconcileFixture(t)
	target := offeredTarget(t, store, created.ID)
	fresh := fixedAutoAdvanceNow().Add(-time.Minute)
	store.targets[target.ID].OfferedAt = &fresh

	skipped, err := svc.ReconcileOfferedTargets(context.Background(), fixedAutoAdvanceNow())
	if err != nil {
		t.Fatalf("ReconcileOfferedTargets: %v", err)
	}
	if skipped != 0 {
		t.Fatalf("skipped = %d，期望 0", skipped)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, target.EndpointID)
	if got.Status != inventory.RolloutTargetOffered {
		t.Fatalf("未过期 target 被误收敛: %+v", got)
	}
}

func TestReconcileFailsDeliveredStaleOfferedTarget(t *testing.T) {
	svc, store, created := reconcileFixture(t)
	target := offeredTarget(t, store, created.ID)
	stale := fixedAutoAdvanceNow().Add(-2 * time.Hour)
	store.targets[target.ID].OfferedAt = &stale
	delivered := fixedAutoAdvanceNow().Add(-90 * time.Minute)
	for key, action := range store.actions {
		if action.ID == target.ActionID {
			action.DeliveredAt = &delivered
			store.actions[key] = action
		}
	}

	converged, err := svc.ReconcileOfferedTargets(context.Background(), fixedAutoAdvanceNow())
	if err != nil {
		t.Fatalf("ReconcileOfferedTargets: %v", err)
	}
	if converged != 1 {
		t.Fatalf("converged = %d，期望 1", converged)
	}
	got, err := store.GetRolloutTarget(context.Background(), "org-1", created.ID, target.EndpointID)
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	if got.Status != inventory.RolloutTargetFailed {
		t.Fatalf("已投递且过期的 offered target 应收敛为 failed: %+v", got)
	}
	if got.ErrorCode != "offer_expired" {
		t.Fatalf("error_code = %q，期望 offer_expired", got.ErrorCode)
	}
	if _, active := store.active[target.EndpointID]; active {
		t.Fatal("收敛后端点活动占用未释放")
	}
	// 重复扫描幂等。
	again, err := svc.ReconcileOfferedTargets(context.Background(), fixedAutoAdvanceNow())
	if err != nil || again != 0 {
		t.Fatalf("重复收敛 = %d, %v；期望 0, nil", again, err)
	}
}

// 过期口径必须用实际投递时间：暂停很久后才投递的 target（offered_at 很旧、
// delivered_at 很新）不能在投递后立即被判失败。
func TestReconcileLeavesDeliveredFreshTargetWithStaleOfferUntouched(t *testing.T) {
	svc, store, created := reconcileFixture(t)
	target := offeredTarget(t, store, created.ID)
	staleOffer := fixedAutoAdvanceNow().Add(-2 * time.Hour)
	store.targets[target.ID].OfferedAt = &staleOffer
	freshDelivery := fixedAutoAdvanceNow().Add(-time.Minute)
	for key, action := range store.actions {
		if action.ID == target.ActionID {
			action.DeliveredAt = &freshDelivery
			store.actions[key] = action
		}
	}

	converged, err := svc.ReconcileOfferedTargets(context.Background(), fixedAutoAdvanceNow())
	if err != nil {
		t.Fatalf("ReconcileOfferedTargets: %v", err)
	}
	if converged != 0 {
		t.Fatalf("offered_at 旧但 delivered_at 新的 target 不得收敛，converged = %d", converged)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, target.EndpointID)
	if got.Status != inventory.RolloutTargetOffered {
		t.Fatalf("刚投递的 target 被误收敛: %+v", got)
	}
}

func TestReconcileLeavesDeliveredFreshOfferedTargetUntouched(t *testing.T) {
	svc, store, created := reconcileFixture(t)
	target := offeredTarget(t, store, created.ID)
	fresh := fixedAutoAdvanceNow().Add(-time.Minute)
	store.targets[target.ID].OfferedAt = &fresh
	delivered := fixedAutoAdvanceNow().Add(-time.Minute)
	for key, action := range store.actions {
		if action.ID == target.ActionID {
			action.DeliveredAt = &delivered
			store.actions[key] = action
		}
	}

	converged, err := svc.ReconcileOfferedTargets(context.Background(), fixedAutoAdvanceNow())
	if err != nil {
		t.Fatalf("ReconcileOfferedTargets: %v", err)
	}
	if converged != 0 {
		t.Fatalf("TTL 内的已投递 target 不得收敛，converged = %d", converged)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, target.EndpointID)
	if got.Status != inventory.RolloutTargetOffered {
		t.Fatalf("TTL 内的已投递 target 被误收敛: %+v", got)
	}
}
