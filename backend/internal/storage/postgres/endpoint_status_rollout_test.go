package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

func onlyTarget(t *testing.T, store *Store, ctx context.Context, orgID, rolloutID string) inventory.RolloutTarget {
	t.Helper()
	targets, _, err := store.ListRolloutTargets(ctx, orgID, rolloutID, inventory.RolloutTargetFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListRolloutTargets: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("期望 1 个 target，得到 %d", len(targets))
	}
	return targets[0]
}

// 撤销端点后，已进入执行阶段的 target 不可能再收到 Agent 回报；必须收敛为
// skipped，否则当前波永远无法结束，Promote 报 unfinished targets。
func TestRevokeEndpointSkipsInFlightRolloutTarget(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, _ := seedOfferedRollout(t, store, ctx, orgID, "host-revoked-applying")
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollout_targets SET status = 'applying', stage = 'applying' WHERE id::text = $1`,
		target.ID); err != nil {
		t.Fatalf("置 target 为 applying: %v", err)
	}

	if err := store.SetEndpointStatus(ctx, orgID, target.EndpointID, inventory.EndpointRevoked); err != nil {
		t.Fatalf("SetEndpointStatus: %v", err)
	}

	got := onlyTarget(t, store, ctx, orgID, created.ID)
	if got.Status != inventory.RolloutTargetSkipped {
		t.Fatalf("撤销端点后 target 应为 skipped，得到 %s", got.Status)
	}
	if got.ErrorCode != "endpoint_revoked" || got.ErrorDetail == "" {
		t.Fatalf("应记录 endpoint_revoked 原因，得到 code=%q detail=%q", got.ErrorCode, got.ErrorDetail)
	}

	// 波次不再被撤销端点阻塞，管理员可以正常推进计划。
	svc := rollout.NewService(store, nil)
	if _, err := svc.Promote(ctx, orgID, created.ID); err != nil {
		t.Fatalf("撤销后 Promote 应成功: %v", err)
	}
}

// 未来波次中仍为 pending 的 target 同样不可能完成，撤销端点时必须一并收敛。
func TestRevokeEndpointSkipsPendingRolloutTarget(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	futureEP := seedRolloutEndpoint(t, store, ctx, orgID, "host-revoked-pending", "darwin", "arm64", "0.4.6")
	created := seedAutoAdvanceRollout(t, store, ctx, orgID, []string{futureEP}, true, nil, nil, nil)
	wave := rolloutWaveBySeq(t, store, ctx, orgID, created.ID, 1)
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollout_waves SET status = 'active', started_at = now() WHERE id::text = $1`,
		wave.ID); err != nil {
		t.Fatalf("激活第一波: %v", err)
	}

	if err := store.SetEndpointStatus(ctx, orgID, futureEP, inventory.EndpointRevoked); err != nil {
		t.Fatalf("SetEndpointStatus: %v", err)
	}

	got := onlyTarget(t, store, ctx, orgID, created.ID)
	if got.Status != inventory.RolloutTargetSkipped || got.ErrorCode != "endpoint_revoked" {
		t.Fatalf("pending target 应被收敛为 skipped/endpoint_revoked，得到 %s/%q", got.Status, got.ErrorCode)
	}
}

// 已终态 target 是历史证据，撤销端点不能改写。
func TestRevokeEndpointLeavesTerminalRolloutTargetUntouched(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, _ := seedOfferedRollout(t, store, ctx, orgID, "host-revoked-verified")
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollout_targets SET status = 'verified', verified_at = now() WHERE id::text = $1`,
		target.ID); err != nil {
		t.Fatalf("置 target 为 verified: %v", err)
	}

	if err := store.SetEndpointStatus(ctx, orgID, target.EndpointID, inventory.EndpointRevoked); err != nil {
		t.Fatalf("SetEndpointStatus: %v", err)
	}

	got := onlyTarget(t, store, ctx, orgID, created.ID)
	if got.Status != inventory.RolloutTargetVerified {
		t.Fatalf("终态 target 不应被撤销改写，得到 %s", got.Status)
	}
}

// 卸载完成同样使端点无法回报，未完成 target 必须收敛。
func TestUninstallEndpointSkipsNonTerminalRolloutTarget(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	created, target, _ := seedOfferedRollout(t, store, ctx, orgID, "host-uninstalled")

	if err := store.SetEndpointStatus(ctx, orgID, target.EndpointID, inventory.EndpointUninstalled); err != nil {
		t.Fatalf("SetEndpointStatus: %v", err)
	}

	got := onlyTarget(t, store, ctx, orgID, created.ID)
	if got.Status != inventory.RolloutTargetSkipped || got.ErrorCode != "endpoint_uninstalled" {
		t.Fatalf("卸载后 target 应收敛为 skipped/endpoint_uninstalled，得到 %s/%q", got.Status, got.ErrorCode)
	}
}
