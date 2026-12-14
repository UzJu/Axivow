package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// 编译期断言：*Store 满足 rollout.Store 端口，避免投递层外观方法所需的存储
// 方法缺失只在生产装配时才暴露（rollout 包本身不 import postgres）。
var _ rollout.Store = (*Store)(nil)

func agentRolloutTestSetup(t *testing.T) (*Store, context.Context, string) {
	t.Helper()
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000009"
	bootstrapOrg(ctx, t, store, orgID, "org-rollout", "admin")
	return store, ctx, orgID
}

func seedRolloutEndpoint(t *testing.T, store *Store, ctx context.Context, orgID, hostname, osName, arch, version string) string {
	t.Helper()
	ep, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: hostname, OS: osName, Architecture: arch, Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO agent_installations (organization_id, endpoint_id, installation_id, agent_version, token_hash)
VALUES ($1, $2, $3, $4, $5)`,
		orgID, ep.ID, "installation-"+hostname, version, "hash-"+hostname); err != nil {
		t.Fatalf("插入安装记录: %v", err)
	}
	return ep.ID
}

func seedRollout(t *testing.T, store *Store, ctx context.Context, orgID string, endpoints []string) inventory.AgentRollout {
	t.Helper()
	rollout := inventory.AgentRollout{
		TargetVersion:    "0.5.0",
		RollbackVersion:  "0.4.6",
		Status:           inventory.RolloutActive,
		Scope:            inventory.RolloutScope{Type: "group", GroupIDs: []string{"00000000-0000-4000-8000-0000000000aa"}},
		FailureThreshold: 0.1,
		CreatedBy:        "",
	}
	waves := []inventory.RolloutWave{
		{Seq: 1, Percent: 50, Status: inventory.WavePending},
		{Seq: 2, Percent: 50, Status: inventory.WavePending},
	}
	var drafts []inventory.RolloutTargetDraft
	for i, endpointID := range endpoints {
		drafts = append(drafts, inventory.RolloutTargetDraft{
			WaveSeq: i%2 + 1, EndpointID: endpointID, OS: "darwin", Arch: "arm64", FromVersion: "0.4.6",
		})
	}
	created, err := store.CreateRollout(ctx, orgID, rollout, waves, drafts)
	if err != nil {
		t.Fatalf("CreateRollout: %v", err)
	}
	return created
}

func TestCreateRolloutPersistsWavesAndTargets(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	ep1 := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	ep2 := seedRolloutEndpoint(t, store, ctx, orgID, "host-2", "linux", "amd64", "0.4.6")
	created := seedRollout(t, store, ctx, orgID, []string{ep1, ep2})

	if created.ID == "" || created.Status != inventory.RolloutActive {
		t.Fatalf("创建结果不完整: %+v", created)
	}
	if created.Scope.Type != "group" || len(created.Scope.GroupIDs) != 1 {
		t.Fatalf("scope 未正确往返: %+v", created.Scope)
	}
	if created.FailureThreshold != 0.1 {
		t.Fatalf("failure_threshold = %v，期望 0.1", created.FailureThreshold)
	}
	waves, err := store.ListRolloutWaves(ctx, orgID, created.ID)
	if err != nil {
		t.Fatalf("ListRolloutWaves: %v", err)
	}
	if len(waves) != 2 || waves[0].Seq != 1 || waves[1].Seq != 2 {
		t.Fatalf("波次不完整: %+v", waves)
	}
	targets, _, err := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListRolloutTargets: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("target 数量 = %d，期望 2", len(targets))
	}
	for _, target := range targets {
		if target.Status != inventory.RolloutTargetPending || target.WaveID == "" {
			t.Fatalf("target 初始状态错误: %+v", target)
		}
	}
}

func TestCreateRolloutRejectsSecondActiveTargetForEndpoint(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	ep := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	seedRollout(t, store, ctx, orgID, []string{ep})

	_, err := store.CreateRollout(ctx, orgID, inventory.AgentRollout{
		TargetVersion: "0.6.0", Status: inventory.RolloutActive,
		Scope:            inventory.RolloutScope{Type: "group", GroupIDs: []string{"g"}},
		FailureThreshold: 0.2,
	}, []inventory.RolloutWave{{Seq: 1, Percent: 100, Status: inventory.WavePending}},
		[]inventory.RolloutTargetDraft{{WaveSeq: 1, EndpointID: ep, OS: "darwin", Arch: "arm64", FromVersion: "0.4.6"}})
	if !errors.Is(err, inventory.ErrRolloutConflict) {
		t.Fatalf("err = %v，期望 ErrRolloutConflict", err)
	}
}

func TestApplyRolloutTransitionIsCompareAndSet(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	ep := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	created := seedRollout(t, store, ctx, orgID, []string{ep})
	waves, _ := store.ListRolloutWaves(ctx, orgID, created.ID)
	targets, _, _ := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 10})

	now := time.Now().UTC()
	err := store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive, StartedAt: &now,
		Waves:   []inventory.WaveTransition{{WaveID: waves[0].ID, From: inventory.WavePending, To: inventory.WaveActive, StartedAt: &now}},
		Targets: []inventory.TargetTransition{{TargetID: targets[0].ID, From: inventory.RolloutTargetPending, To: inventory.RolloutTargetOffered}},
	})
	if err != nil {
		t.Fatalf("ApplyRolloutTransition: %v", err)
	}
	got, err := store.GetRollout(ctx, orgID, created.ID)
	if err != nil || got.StartedAt == nil {
		t.Fatalf("started_at 未写入: %+v, err=%v", got, err)
	}

	// 同一 from 状态重复迁移必须冲突，而不是无条件覆盖。
	err = store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutPaused, To: inventory.RolloutAborted,
	})
	if !errors.Is(err, inventory.ErrRolloutStateConflict) {
		t.Fatalf("err = %v，期望 ErrRolloutStateConflict", err)
	}
}

func TestActiveRolloutEndpointIDsOnlyReturnsNonTerminalTargets(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	ep := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	created := seedRollout(t, store, ctx, orgID, []string{ep})

	got, err := store.ActiveRolloutEndpointIDs(ctx, orgID)
	if err != nil {
		t.Fatalf("ActiveRolloutEndpointIDs: %v", err)
	}
	if got[ep] != created.ID {
		t.Fatalf("映射 = %+v，期望 %s -> %s", got, ep, created.ID)
	}

	targets, _, _ := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 10})
	if err := store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targets[0].ID, From: inventory.RolloutTargetPending, To: inventory.RolloutTargetSkipped}},
	}); err != nil {
		t.Fatalf("标记 skipped: %v", err)
	}
	got, err = store.ActiveRolloutEndpointIDs(ctx, orgID)
	if err != nil {
		t.Fatalf("ActiveRolloutEndpointIDs: %v", err)
	}
	if _, ok := got[ep]; ok {
		t.Fatalf("终态 target 不应再占用端点: %+v", got)
	}
}

func TestMarkTargetOfferedIsIdempotent(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	ep := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	created := seedRollout(t, store, ctx, orgID, []string{ep})
	targets, _, _ := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 10})

	ok, err := store.MarkTargetOffered(ctx, orgID, targets[0].ID, "action-1")
	if err != nil || !ok {
		t.Fatalf("MarkTargetOffered = %v, %v；期望 true", ok, err)
	}
	ok, err = store.MarkTargetOffered(ctx, orgID, targets[0].ID, "action-2")
	if err != nil || ok {
		t.Fatalf("第二次 MarkTargetOffered 应为 false，得到 %v, %v", ok, err)
	}
	got, err := store.GetRolloutTarget(ctx, orgID, created.ID, ep)
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	if got.Status != inventory.RolloutTargetOffered || got.ActionID != "action-1" {
		t.Fatalf("target = %+v", got)
	}
	if got.OfferedAt == nil {
		t.Fatal("offered_at 未写入")
	}
}

func TestActionIDByIdempotencyKey(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	action, err := store.CreateAction(ctx, orgID, runtime.Action{
		Type: "upgrade", TargetType: "endpoint", TargetID: "00000000-0000-4000-8000-0000000000bb",
		Status: runtime.ActionRequested, Reason: "0.5.0", IdempotencyKey: "upgrade-rollout-r-t",
	})
	if err != nil {
		t.Fatalf("CreateAction: %v", err)
	}
	got, err := store.ActionIDByIdempotencyKey(ctx, orgID, "upgrade-rollout-r-t")
	if err != nil || got != action.ID {
		t.Fatalf("ActionIDByIdempotencyKey = %q, %v；期望 %q", got, err, action.ID)
	}
	if _, err := store.ActionIDByIdempotencyKey(ctx, orgID, "missing"); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("未知 key 应返回 ErrNotFound，得到 %v", err)
	}
}

func TestListGroupEndpointsExcludesRevoked(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	group, err := store.CreateEndpointGroup(ctx, orgID, inventory.EndpointGroupCreate{Name: "fleet"})
	if err != nil {
		t.Fatalf("CreateEndpointGroup: %v", err)
	}
	groupID := group.ID
	var endpoints []inventory.Endpoint
	for _, host := range []string{"host-1", "host-2", "host-3"} {
		ep, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
			Hostname: host, OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline, GroupID: &groupID,
		})
		if err != nil {
			t.Fatalf("CreateEndpoint: %v", err)
		}
		endpoints = append(endpoints, ep)
	}
	if err := store.SetEndpointStatus(ctx, orgID, endpoints[1].ID, inventory.EndpointRevoked); err != nil {
		t.Fatalf("SetEndpointStatus(revoked): %v", err)
	}
	if err := store.SetEndpointStatus(ctx, orgID, endpoints[2].ID, inventory.EndpointUninstalling); err != nil {
		t.Fatalf("SetEndpointStatus(uninstalling): %v", err)
	}
	got, err := store.ListGroupEndpoints(ctx, orgID, []string{groupID})
	if err != nil {
		t.Fatalf("ListGroupEndpoints: %v", err)
	}
	if len(got) != 1 || got[0].ID != endpoints[0].ID {
		t.Fatalf("结果 = %+v，期望只返回在线端点（排除 revoked 与 uninstalling）", got)
	}
}

// 游标必须指向仍存在的行；否则 keyset 子查询会静默返回空页，看起来像
// “没有更多数据”。非法 UUID 也不能进入 uuid 类型参数。
func TestListRolloutsCursorRequiresExistingAnchor(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	ep1 := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	ep2 := seedRolloutEndpoint(t, store, ctx, orgID, "host-2", "darwin", "arm64", "0.4.6")
	if _, err := store.pool.Exec(ctx, `
INSERT INTO endpoint_groups (organization_id, id, name)
VALUES ($1, $2::uuid, $3)`,
		orgID, "00000000-0000-4000-8000-0000000000aa", "办公区 Mac"); err != nil {
		t.Fatalf("插入设备组: %v", err)
	}
	seedRollout(t, store, ctx, orgID, []string{ep1})
	seedRollout(t, store, ctx, orgID, []string{ep2})

	first, cursor, err := store.ListRollouts(ctx, orgID, inventory.RolloutFilter{Limit: 1})
	if err != nil || len(first) != 1 || cursor == "" {
		t.Fatalf("第一页 = %d, cursor=%q, err=%v", len(first), cursor, err)
	}
	// 列表项必须带完整进度与批次统计，控制台不再逐行读取详情。
	if first[0].TargetCounts[string(inventory.RolloutTargetPending)] != 1 {
		t.Fatalf("列表 target_counts = %+v", first[0].TargetCounts)
	}
	if len(first[0].Waves) != 2 || first[0].Waves[0].TargetCount+first[0].Waves[1].TargetCount != 1 {
		t.Fatalf("列表 waves = %+v", first[0].Waves)
	}
	if len(first[0].GroupNames) != 1 || first[0].GroupNames[0] != "办公区 Mac" {
		t.Fatalf("列表 group_names = %+v", first[0].GroupNames)
	}
	byVersion, _, err := store.ListRollouts(ctx, orgID, inventory.RolloutFilter{TargetVersion: "0.5.0"})
	if err != nil || len(byVersion) != 2 {
		t.Fatalf("target_version 过滤 = %d, err=%v", len(byVersion), err)
	}
	if none, _, err := store.ListRollouts(ctx, orgID, inventory.RolloutFilter{TargetVersion: "9.9.9"}); err != nil || len(none) != 0 {
		t.Fatalf("不匹配版本 = %d, err=%v", len(none), err)
	}
	second, next, err := store.ListRollouts(ctx, orgID, inventory.RolloutFilter{Cursor: cursor, Limit: 1})
	if err != nil || len(second) != 1 || second[0].ID == first[0].ID || next != "" {
		t.Fatalf("第二页 = %+v, next=%q, err=%v", second, next, err)
	}
	if _, _, err := store.ListRollouts(ctx, orgID, inventory.RolloutFilter{
		Cursor: "00000000-0000-4000-8000-00000000dead",
	}); !errors.Is(err, inventory.ErrInvalidCursor) {
		t.Fatalf("缺失游标行应返回 ErrInvalidCursor，得到 %v", err)
	}
	if _, _, err := store.ListRollouts(ctx, orgID, inventory.RolloutFilter{Cursor: "not-a-uuid"}); !errors.Is(err, inventory.ErrInvalidCursor) {
		t.Fatalf("非法游标应返回 ErrInvalidCursor，得到 %v", err)
	}
}

func TestListRolloutTargetsCursorRequiresExistingAnchor(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	ep1 := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	ep2 := seedRolloutEndpoint(t, store, ctx, orgID, "host-2", "darwin", "arm64", "0.4.6")
	created := seedRollout(t, store, ctx, orgID, []string{ep1, ep2})

	first, cursor, err := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 1})
	if err != nil || len(first) != 1 || cursor == "" {
		t.Fatalf("第一页 = %d, cursor=%q, err=%v", len(first), cursor, err)
	}
	if first[0].Hostname == "" {
		t.Fatalf("target 必须带端点主机名: %+v", first[0])
	}
	waves, err := store.ListRolloutWaves(ctx, orgID, created.ID)
	if err != nil || len(waves) == 0 {
		t.Fatalf("waves = %+v, err=%v", waves, err)
	}
	inWave, _, err := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{
		WaveID: waves[0].ID, Limit: 200,
	})
	if err != nil {
		t.Fatalf("wave_id 过滤: %v", err)
	}
	for _, target := range inWave {
		if target.WaveID != waves[0].ID {
			t.Fatalf("wave_id 过滤返回了其他批次: %+v", target)
		}
	}
	second, next, err := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Cursor: cursor, Limit: 1})
	if err != nil || len(second) != 1 || second[0].ID == first[0].ID || next != "" {
		t.Fatalf("第二页 = %+v, next=%q, err=%v", second, next, err)
	}
	if _, _, err := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{
		Cursor: "00000000-0000-4000-8000-00000000dead",
	}); !errors.Is(err, inventory.ErrInvalidCursor) {
		t.Fatalf("缺失游标行应返回 ErrInvalidCursor，得到 %v", err)
	}
	if _, _, err := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Cursor: "not-a-uuid"}); !errors.Is(err, inventory.ErrInvalidCursor) {
		t.Fatalf("非法游标应返回 ErrInvalidCursor，得到 %v", err)
	}
}
