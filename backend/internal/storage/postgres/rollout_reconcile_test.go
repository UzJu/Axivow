package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// seedOfferedRollout 创建一个 active 计划、激活第一波并物化 upgrade action，
// 使端点 target 处于 offered。返回计划、target 与 action ID。
func seedOfferedRollout(t *testing.T, store *Store, ctx context.Context, orgID, hostname string) (inventory.AgentRollout, inventory.RolloutTarget, string) {
	t.Helper()
	ep := seedRolloutEndpoint(t, store, ctx, orgID, hostname, "darwin", "arm64", "0.4.6")
	created := seedAutoAdvanceRollout(t, store, ctx, orgID, []string{ep}, true, nil, nil, nil)
	wave := rolloutWaveBySeq(t, store, ctx, orgID, created.ID, 1)
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollout_waves SET status = 'active', started_at = now() WHERE id::text = $1`, wave.ID); err != nil {
		t.Fatalf("激活第一波: %v", err)
	}
	svc := rollout.NewService(store, nil)
	if _, err := svc.MaterializeWave(ctx, orgID, created.ID); err != nil {
		t.Fatalf("MaterializeWave: %v", err)
	}
	targets, _, err := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListRolloutTargets: %v", err)
	}
	if len(targets) != 1 || targets[0].Status != inventory.RolloutTargetOffered || targets[0].ActionID == "" {
		t.Fatalf("target 未物化为 offered: %+v", targets)
	}
	return created, targets[0], targets[0].ActionID
}

func setTargetOfferedAt(t *testing.T, store *Store, ctx context.Context, targetID string, at time.Time) {
	t.Helper()
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollout_targets SET offered_at = $2 WHERE id::text = $1`, targetID, at); err != nil {
		t.Fatalf("回写 offered_at: %v", err)
	}
}

func setActionDeliveredAt(t *testing.T, store *Store, ctx context.Context, actionID string, at time.Time) {
	t.Helper()
	if _, err := store.pool.Exec(ctx,
		`UPDATE control_actions SET delivered_at = $2 WHERE id::text = $1`, actionID, at); err != nil {
		t.Fatalf("回写 delivered_at: %v", err)
	}
}

func TestReconcileSkipsStaleOfferedTargetInDB(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, _ := seedOfferedRollout(t, store, ctx, orgID, "host-stale")
	setTargetOfferedAt(t, store, ctx, target.ID, time.Now().UTC().Add(-2*time.Hour))

	svc := rollout.NewService(store, nil, rollout.WithUpgradeOfferTTL(time.Hour))
	skipped, err := svc.ReconcileOfferedTargets(ctx, time.Now().UTC())
	if err != nil {
		t.Fatalf("ReconcileOfferedTargets: %v", err)
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d，期望 1", skipped)
	}
	got, err := store.GetRolloutTarget(ctx, orgID, created.ID, target.EndpointID)
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	if got.Status != inventory.RolloutTargetSkipped {
		t.Fatalf("过期 offered target 未收敛: %+v", got)
	}
	// 幂等：重复收敛不再产生变更。
	if again, err := svc.ReconcileOfferedTargets(ctx, time.Now().UTC()); err != nil || again != 0 {
		t.Fatalf("重复收敛 = %d, %v；期望 0, nil", again, err)
	}
}

func TestReconcileSkipsOfferedTargetOfTerminalPlanInDB(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, _ := seedOfferedRollout(t, store, ctx, orgID, "host-terminal")
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollouts SET status = 'aborted', completed_at = now() WHERE id::text = $1`, created.ID); err != nil {
		t.Fatalf("置终态: %v", err)
	}

	svc := rollout.NewService(store, nil, rollout.WithUpgradeOfferTTL(24*time.Hour))
	skipped, err := svc.ReconcileOfferedTargets(ctx, time.Now().UTC())
	if err != nil || skipped != 1 {
		t.Fatalf("ReconcileOfferedTargets = %d, %v；期望 1, nil", skipped, err)
	}
	got, err := store.GetRolloutTarget(ctx, orgID, created.ID, target.EndpointID)
	if err != nil || got.Status != inventory.RolloutTargetSkipped {
		t.Fatalf("终态计划 target 未收敛: %+v, err = %v", got, err)
	}
}

func TestReconcileLeavesFreshOrDeliveredFreshTargetsUntouchedInDB(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, actionID := seedOfferedRollout(t, store, ctx, orgID, "host-fresh")
	svc := rollout.NewService(store, nil, rollout.WithUpgradeOfferTTL(24*time.Hour))

	// 新鲜的 offered target 不收敛。
	if skipped, err := svc.ReconcileOfferedTargets(ctx, time.Now().UTC()); err != nil || skipped != 0 {
		t.Fatalf("新鲜 target = %d, %v；期望 0, nil", skipped, err)
	}
	// 已投递但仍在 TTL 内的 target 也不收敛，不因计划终态提前失败。
	// offered_at 很旧（模拟暂停很久后才投递），但实际投递时间是新的。
	setTargetOfferedAt(t, store, ctx, target.ID, time.Now().UTC().Add(-2*time.Hour))
	if err := store.MarkActionDelivered(ctx, orgID, actionID); err != nil {
		t.Fatalf("MarkActionDelivered: %v", err)
	}
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollouts SET status = 'aborted' WHERE id::text = $1`, created.ID); err != nil {
		t.Fatalf("置终态: %v", err)
	}
	if skipped, err := svc.ReconcileOfferedTargets(ctx, time.Now().UTC()); err != nil || skipped != 0 {
		t.Fatalf("已投递未过期 target = %d, %v；期望 0, nil", skipped, err)
	}
	got, _ := store.GetRolloutTarget(ctx, orgID, created.ID, target.EndpointID)
	if got.Status != inventory.RolloutTargetOffered {
		t.Fatalf("已投递未过期 target 被误改写: %+v", got)
	}
}

func TestReconcileFailsDeliveredStaleTargetInDB(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, actionID := seedOfferedRollout(t, store, ctx, orgID, "host-delivered-stale")
	if err := store.MarkActionDelivered(ctx, orgID, actionID); err != nil {
		t.Fatalf("MarkActionDelivered: %v", err)
	}
	setActionDeliveredAt(t, store, ctx, actionID, time.Now().UTC().Add(-2*time.Hour))
	setTargetOfferedAt(t, store, ctx, target.ID, time.Now().UTC().Add(-2*time.Hour))

	svc := rollout.NewService(store, nil, rollout.WithUpgradeOfferTTL(time.Hour))
	converged, err := svc.ReconcileOfferedTargets(ctx, time.Now().UTC())
	if err != nil {
		t.Fatalf("ReconcileOfferedTargets: %v", err)
	}
	if converged != 1 {
		t.Fatalf("converged = %d，期望 1", converged)
	}
	got, err := store.GetRolloutTarget(ctx, orgID, created.ID, target.EndpointID)
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	if got.Status != inventory.RolloutTargetFailed || got.ErrorCode != "offer_expired" {
		t.Fatalf("已投递超时 target 应为 failed/offer_expired: %+v", got)
	}
}

func TestReconcileConcurrentSweepsSkipOnce(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, _ := seedOfferedRollout(t, store, ctx, orgID, "host-concurrent")
	setTargetOfferedAt(t, store, ctx, target.ID, time.Now().UTC().Add(-2*time.Hour))
	svc := rollout.NewService(store, nil, rollout.WithUpgradeOfferTTL(time.Hour))

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		total   int
		results []error
	)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := svc.ReconcileOfferedTargets(ctx, time.Now().UTC())
			mu.Lock()
			total += n
			results = append(results, err)
			mu.Unlock()
		}()
	}
	wg.Wait()
	for _, err := range results {
		if err != nil {
			t.Fatalf("并发收敛返回错误: %v", err)
		}
	}
	if total != 1 {
		t.Fatalf("并发收敛总数 = %d，期望 1（From=offered CAS）", total)
	}
	got, err := store.GetRolloutTarget(ctx, orgID, created.ID, target.EndpointID)
	if err != nil || got.Status != inventory.RolloutTargetSkipped {
		t.Fatalf("并发收敛后 target 应为 skipped: %+v, err = %v", got, err)
	}
}

func TestAbortSkipsUndeliveredOfferedTargetInDB(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, _ := seedOfferedRollout(t, store, ctx, orgID, "host-abort")
	svc := rollout.NewService(store, nil)
	if _, err := svc.Abort(ctx, orgID, created.ID, "取消发布"); err != nil {
		t.Fatalf("Abort: %v", err)
	}
	got, err := store.GetRolloutTarget(ctx, orgID, created.ID, target.EndpointID)
	if err != nil || got.Status != inventory.RolloutTargetSkipped {
		t.Fatalf("abort 后未投递 offered target 应为 skipped: %+v, err = %v", got, err)
	}
}

func TestAbortSkipsDeliveredOfferedTargetInDB(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, actionID := seedOfferedRollout(t, store, ctx, orgID, "host-abort-delivered")
	if err := store.MarkActionDelivered(ctx, orgID, actionID); err != nil {
		t.Fatalf("MarkActionDelivered: %v", err)
	}
	svc := rollout.NewService(store, nil)
	if _, err := svc.Abort(ctx, orgID, created.ID, "取消发布"); err != nil {
		t.Fatalf("Abort: %v", err)
	}
	got, err := store.GetRolloutTarget(ctx, orgID, created.ID, target.EndpointID)
	if err != nil || got.Status != inventory.RolloutTargetSkipped {
		t.Fatalf("abort 后已投递未执行 offered target 应为 skipped: %+v, err = %v", got, err)
	}
	if got.ErrorCode != "rollout_aborted" || got.ErrorDetail != "取消发布" {
		t.Fatalf("中止原因未记录: %+v", got)
	}
}

func TestConfirmTargetVerifiedUsesEndpointIndexedLookup(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, _ := seedOfferedRollout(t, store, ctx, orgID, "host-restart")
	if err := store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{
			TargetID: target.ID, From: inventory.RolloutTargetOffered, To: inventory.RolloutTargetRestarted,
		}},
	}); err != nil {
		t.Fatalf("推进 restarted: %v", err)
	}

	got, ok, err := store.GetRestartedTargetByEndpoint(ctx, orgID, target.EndpointID)
	if err != nil || !ok || got.ID != target.ID {
		t.Fatalf("GetRestartedTargetByEndpoint = %+v, %v, %v", got, ok, err)
	}
	if _, ok, err := store.GetRestartedTargetByEndpoint(ctx, orgID, "00000000-0000-4000-8000-00000000dead"); err != nil || ok {
		t.Fatalf("其他端点不应返回 restarted target: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.GetRestartedTargetByEndpoint(ctx, "00000000-0000-4000-8000-0000000000ff", target.EndpointID); err != nil || ok {
		t.Fatalf("跨组织读取泄漏: ok=%v err=%v", ok, err)
	}

	svc := rollout.NewService(store, nil)
	count, err := svc.ConfirmTargetVerifiedByEndpoint(ctx, orgID, target.EndpointID, "0.5.0")
	if err != nil || count != 1 {
		t.Fatalf("ConfirmTargetVerifiedByEndpoint = %d, %v；期望 1, nil", count, err)
	}
	verified, err := store.GetRolloutTarget(ctx, orgID, created.ID, target.EndpointID)
	if err != nil || verified.Status != inventory.RolloutTargetVerified {
		t.Fatalf("target 未 verified: %+v, err = %v", verified, err)
	}
}
