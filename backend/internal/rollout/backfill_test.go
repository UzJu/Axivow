package rollout

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// manualBackfillFixture 构造一个手动（auto_advance=false）active 计划：第一波
// 已激活但物化未执行，第二波仍 pending。
func manualBackfillFixture(t *testing.T) (*Service, *fakeStore, inventory.AgentRollout) {
	t.Helper()
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	in := autoAdvanceInput()
	in.AutoAdvance = false
	created, err := svc.Create(context.Background(), "org-1", "admin", in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	activateFirstWaveWithoutMaterialize(t, store, created.Rollout.ID)
	if len(store.actions) != 0 {
		t.Fatalf("前置条件：不应已有 action，实际 %d", len(store.actions))
	}
	return svc, store, created.Rollout
}

func TestBackfillMaterializationFillsManualActivePlanWithoutPromotion(t *testing.T) {
	svc, store, rollout := manualBackfillFixture(t)

	filled, err := svc.BackfillMaterialization(context.Background())
	if err != nil {
		t.Fatalf("BackfillMaterialization: %v", err)
	}
	if filled != 1 {
		t.Fatalf("filled = %d，期望 1", filled)
	}
	assertWaveMaterialized(t, store, rollout.ID, 1)
	if len(store.actions) != 1 {
		t.Fatalf("补物化后 action 数 = %d，期望 1", len(store.actions))
	}
	waves, err := store.ListRolloutWaves(context.Background(), "org-1", rollout.ID)
	if err != nil {
		t.Fatalf("ListRolloutWaves: %v", err)
	}
	if len(waves) != 2 || waves[0].Status != inventory.WaveActive || waves[1].Status != inventory.WavePending {
		t.Fatalf("补物化不得推进波次: %+v", waves)
	}
	got, err := store.GetRollout(context.Background(), "org-1", rollout.ID)
	if err != nil || got.Status != inventory.RolloutActive {
		t.Fatalf("补物化不得推进计划: %+v, err = %v", got, err)
	}
}

func TestBackfillMaterializationIsIdempotent(t *testing.T) {
	svc, store, rollout := manualBackfillFixture(t)
	ctx := context.Background()

	if _, err := svc.BackfillMaterialization(ctx); err != nil {
		t.Fatalf("第一次 BackfillMaterialization: %v", err)
	}
	afterFirst := len(store.actions)
	filled, err := svc.BackfillMaterialization(ctx)
	if err != nil || filled != 0 {
		t.Fatalf("重复补物化 = %d, %v；期望 0, nil", filled, err)
	}
	if len(store.actions) != afterFirst {
		t.Fatalf("重复补物化产生新 action: %d -> %d", afterFirst, len(store.actions))
	}
	assertWaveMaterialized(t, store, rollout.ID, 1)
}
