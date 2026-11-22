package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// compile-time assertion: *Store 实现 plan-level rollback 端口。
var _ rollout.RollbackStore = (*Store)(nil)

func setEndpointAgentVersion(t *testing.T, store *Store, ctx context.Context, orgID, endpointID, version string) {
	t.Helper()
	if _, err := store.pool.Exec(ctx, `
UPDATE agent_installations SET agent_version = $1 WHERE organization_id = $2 AND endpoint_id = $3`,
		version, orgID, endpointID); err != nil {
		t.Fatalf("更新端点版本: %v", err)
	}
}

// verifySourceTargets 把源计划的 target 批量推进到指定终态（测试不经过状态机）。
func setSourceTargetStatus(t *testing.T, store *Store, ctx context.Context, orgID, rolloutID string, status map[string]inventory.RolloutTargetStatus) {
	t.Helper()
	targets, _, err := store.ListRolloutTargets(ctx, orgID, rolloutID, inventory.RolloutTargetFilter{Limit: 200})
	if err != nil {
		t.Fatalf("ListRolloutTargets: %v", err)
	}
	transition := inventory.RolloutTransition{
		RolloutID: rolloutID, From: inventory.RolloutActive, To: inventory.RolloutActive,
	}
	for _, target := range targets {
		want, ok := status[target.EndpointID]
		if !ok {
			continue
		}
		transition.Targets = append(transition.Targets, inventory.TargetTransition{
			TargetID: target.ID, From: target.Status, To: want,
		})
	}
	if err := store.ApplyRolloutTransition(ctx, orgID, transition); err != nil {
		t.Fatalf("构造源计划 target 终态: %v", err)
	}
}

func rollbackReleaseLoader() rollout.ReleaseLoader {
	return func() ([]inventory.AgentRelease, error) {
		return []inventory.AgentRelease{
			{Version: "0.5.0", OS: "darwin", Arch: "arm64", MinSourceVersion: "0.4.6"},
			{Version: "0.4.6", OS: "darwin", Arch: "arm64"},
		}, nil
	}
}

func TestListVerifiedRollbackTargetsFiltersIneligibleEndpoints(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	eligible1 := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	eligible2 := seedRolloutEndpoint(t, store, ctx, orgID, "host-2", "darwin", "arm64", "0.4.6")
	revoked := seedRolloutEndpoint(t, store, ctx, orgID, "host-3", "darwin", "arm64", "0.4.6")
	alreadyBack := seedRolloutEndpoint(t, store, ctx, orgID, "host-4", "darwin", "arm64", "0.4.6")
	uninstalled := seedRolloutEndpoint(t, store, ctx, orgID, "host-5", "darwin", "arm64", "0.4.6")
	failed := seedRolloutEndpoint(t, store, ctx, orgID, "host-6", "darwin", "arm64", "0.4.6")

	src := seedRollout(t, store, ctx, orgID,
		[]string{eligible1, eligible2, revoked, alreadyBack, uninstalled, failed})

	for _, id := range []string{eligible1, eligible2, revoked, alreadyBack, uninstalled} {
		setEndpointAgentVersion(t, store, ctx, orgID, id, "0.5.0")
	}
	// alreadyBack 已被降回回滚版本；failed 的 target 不是 verified。
	setEndpointAgentVersion(t, store, ctx, orgID, alreadyBack, "0.4.6")
	setEndpointAgentVersion(t, store, ctx, orgID, failed, "0.5.0")
	if err := store.SetEndpointStatus(ctx, orgID, revoked, inventory.EndpointRevoked); err != nil {
		t.Fatalf("SetEndpointStatus(revoked): %v", err)
	}
	if err := store.SetEndpointStatus(ctx, orgID, uninstalled, inventory.EndpointUninstalled); err != nil {
		t.Fatalf("SetEndpointStatus(uninstalled): %v", err)
	}
	setSourceTargetStatus(t, store, ctx, orgID, src.ID, map[string]inventory.RolloutTargetStatus{
		eligible1:   inventory.RolloutTargetVerified,
		eligible2:   inventory.RolloutTargetVerified,
		revoked:     inventory.RolloutTargetVerified,
		alreadyBack: inventory.RolloutTargetVerified,
		uninstalled: inventory.RolloutTargetVerified,
		failed:      inventory.RolloutTargetFailed,
	})

	targets, excluded, err := store.ListVerifiedRollbackTargets(ctx, orgID, src.ID, "0.4.6")
	if err != nil {
		t.Fatalf("ListVerifiedRollbackTargets: %v", err)
	}
	got := map[string]inventory.RolloutTarget{}
	for _, target := range targets {
		got[target.EndpointID] = target
	}
	if len(got) != 2 || got[eligible1].EndpointID == "" || got[eligible2].EndpointID == "" {
		t.Fatalf("可回滚 target = %+v，期望只含 host-1/host-2", targets)
	}
	for _, target := range targets {
		// from_version 使用当前实际版本，而不是源计划的历史快照。
		if target.FromVersion != "0.5.0" || target.OS != "darwin" || target.Arch != "arm64" {
			t.Fatalf("target 快照字段不正确: %+v", target)
		}
	}
	if excluded != 3 {
		t.Fatalf("excluded = %d，期望 3（revoked/uninstalled/已在回滚版本）", excluded)
	}
}

func TestListEndpointsByIDsRejectsMissingIDs(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	ep1 := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.5.0")
	ep2 := seedRolloutEndpoint(t, store, ctx, orgID, "host-2", "linux", "amd64", "0.5.0")

	got, err := store.ListEndpointsByIDs(ctx, orgID, []string{ep1, ep2})
	if err != nil {
		t.Fatalf("ListEndpointsByIDs: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("返回 %d 个端点，期望 2", len(got))
	}
	byID := map[string]inventory.Endpoint{}
	for _, ep := range got {
		byID[ep.ID] = ep
	}
	if byID[ep2].OS != "linux" || byID[ep2].Architecture != "amd64" || byID[ep2].AgentVersion != "0.5.0" {
		t.Fatalf("端点快照字段不正确: %+v", byID[ep2])
	}
	if _, err := store.ListEndpointsByIDs(ctx, orgID, []string{ep1, "00000000-0000-4000-8000-00000000dead"}); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("缺失 ID 应返回 inventory.ErrNotFound，得到 %v", err)
	}
}

func TestCreateRollbackPlanPersistsReverseRollout(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	ep1 := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	ep2 := seedRolloutEndpoint(t, store, ctx, orgID, "host-2", "darwin", "arm64", "0.4.6")
	src := seedRollout(t, store, ctx, orgID, []string{ep1, ep2})

	// 源计划升级成功：两端点都升到 0.5.0 且 target 已 verified。
	for _, id := range []string{ep1, ep2} {
		setEndpointAgentVersion(t, store, ctx, orgID, id, "0.5.0")
	}
	setSourceTargetStatus(t, store, ctx, orgID, src.ID, map[string]inventory.RolloutTargetStatus{
		ep1: inventory.RolloutTargetVerified,
		ep2: inventory.RolloutTargetVerified,
	})

	svc := rollout.NewService(store, rollbackReleaseLoader())
	res, err := svc.Create(ctx, orgID, "", rollout.CreateInput{RollbackOf: src.ID})
	if err != nil {
		t.Fatalf("Create(RollbackOf): %v", err)
	}
	reverse := res.Rollout
	if !reverse.Rollback || reverse.ParentRolloutID != src.ID ||
		reverse.TargetVersion != "0.4.6" || reverse.RollbackVersion != "0.5.0" ||
		reverse.AutoAdvance || reverse.Status != inventory.RolloutActive {
		t.Fatalf("反向计划字段不正确: %+v", reverse)
	}
	if res.ExcludedTargets != 0 {
		t.Fatalf("ExcludedTargets = %d，期望 0", res.ExcludedTargets)
	}
	// 迁移列可写入并读回。
	stored, err := store.GetRollout(ctx, orgID, reverse.ID)
	if err != nil || !stored.Rollback || stored.ParentRolloutID != src.ID {
		t.Fatalf("rollback/parent_rollout_id 未正确往返: %+v, err = %v", stored, err)
	}
	// 源计划状态不被隐式改写。
	source, err := store.GetRollout(ctx, orgID, src.ID)
	if err != nil || source.Status != src.Status {
		t.Fatalf("源计划状态被改写: %+v, err = %v", source, err)
	}

	waves, err := store.ListRolloutWaves(ctx, orgID, reverse.ID)
	if err != nil || len(waves) != 1 || waves[0].Percent != 100 || waves[0].Seq != 1 {
		t.Fatalf("反向计划波次不正确: %+v, err = %v", waves, err)
	}
	targets, _, err := store.ListRolloutTargets(ctx, orgID, reverse.ID, inventory.RolloutTargetFilter{Limit: 10})
	if err != nil || len(targets) != 2 {
		t.Fatalf("反向计划 target 数量 = %d, err = %v，期望 2", len(targets), err)
	}
	for _, target := range targets {
		if target.Status != inventory.RolloutTargetPending || target.FromVersion != "0.5.0" ||
			target.WaveID != waves[0].ID {
			t.Fatalf("反向计划 target 不正确: %+v", target)
		}
	}

	// 重复回滚：第一个反向计划仍 active，第二次必须被 conflicting_rollout 预检拒绝。
	_, err = svc.Create(ctx, orgID, "", rollout.CreateInput{RollbackOf: src.ID})
	var preflight *rollout.PreflightError
	if !errors.As(err, &preflight) {
		t.Fatalf("第二次回滚 err = %v，期望 PreflightError", err)
	}
	conflict := false
	for _, issue := range preflight.Issues {
		if issue.Code == rollout.IssueConflictingRollout {
			conflict = true
		}
	}
	if !conflict {
		t.Fatalf("第二次回滚 issues = %+v，期望 conflicting_rollout", preflight.Issues)
	}
}
