package rollout

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// newBackfillFixture 构造“波次已激活但物化失败/未执行”的现场：active 波中
// pending target 没有 action，模拟 Start/Promote 提交后物化失败。
func newBackfillFixture(t *testing.T) (*Service, *fakeStore, inventory.AgentRollout) {
	t.Helper()
	now := fixedAutoAdvanceNow()
	store := newFakeStore(nEndpoints(2)...)
	svc := newAutoAdvanceService(store, now, 30*time.Second)
	in := autoAdvanceInput()
	// 手动创建以免 Create 自动启动并物化；激活首波后再标记为自动计划。
	in.AutoAdvance = false
	created, err := svc.Create(context.Background(), "org-1", "admin", in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	activateFirstWaveWithoutMaterialize(t, store, created.Rollout.ID)
	store.rollouts[created.Rollout.ID].AutoAdvance = true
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
