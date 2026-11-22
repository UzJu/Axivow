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

func TestReconcileLeavesDeliveredOfferedTargetUntouched(t *testing.T) {
	svc, store, created := reconcileFixture(t)
	target := offeredTarget(t, store, created.ID)
	stale := fixedAutoAdvanceNow().Add(-2 * time.Hour)
	store.targets[target.ID].OfferedAt = &stale
	delivered := fixedAutoAdvanceNow()
	for key, action := range store.actions {
		if action.ID == target.ActionID {
			action.DeliveredAt = &delivered
			store.actions[key] = action
		}
	}

	skipped, err := svc.ReconcileOfferedTargets(context.Background(), fixedAutoAdvanceNow())
	if err != nil {
		t.Fatalf("ReconcileOfferedTargets: %v", err)
	}
	if skipped != 0 {
		t.Fatalf("已投递的 target 不得收敛，skipped = %d", skipped)
	}
}
