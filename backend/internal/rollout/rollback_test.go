package rollout

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// seedRollbackSource 在 fakeStore 中放一个已完成的源计划。
func seedRollbackSource(store *fakeStore, rollbackVersion string) inventory.AgentRollout {
	src := inventory.AgentRollout{
		ID:               "src-1",
		TargetVersion:    "0.5.0",
		RollbackVersion:  rollbackVersion,
		Status:           inventory.RolloutCompleted,
		Scope:            inventory.RolloutScope{Type: "group", GroupIDs: []string{"group-1"}},
		FailureThreshold: 0.2,
		AutoAdvance:      true,
	}
	store.rollouts[src.ID] = &src
	return src
}

// rollbackCandidates 是已升级到源计划目标版本、可回滚的端点；计划级回滚只
// 对上报 agent:upgrade_offer_v2=supported 的端点生成降级 offer。
func rollbackCandidates() []inventory.Endpoint {
	v2 := []inventory.Capability{{Capability: capabilityUpgradeOfferV2, State: "supported"}}
	return []inventory.Endpoint{
		{ID: "ep-1", Hostname: "host-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0", Capabilities: v2},
		{ID: "ep-2", Hostname: "host-2", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0", Capabilities: v2},
	}
}

func verifiedRollbackTargets(endpointIDs ...string) []inventory.RolloutTarget {
	out := make([]inventory.RolloutTarget, 0, len(endpointIDs))
	for _, endpointID := range endpointIDs {
		out = append(out, inventory.RolloutTarget{
			EndpointID: endpointID, OS: "darwin", Arch: "arm64",
			FromVersion: "0.5.0", Status: inventory.RolloutTargetVerified,
		})
	}
	return out
}

func TestCreateRollbackRequiresRollbackVersion(t *testing.T) {
	svc, store := newTestService(rollbackCandidates()...)
	seedRollbackSource(store, "")
	store.rollbackTargets = verifiedRollbackTargets("ep-1")

	_, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: "src-1"})
	var preflight *PreflightError
	if !errors.As(err, &preflight) {
		t.Fatalf("err = %v，期望 PreflightError", err)
	}
	if len(preflight.Issues) != 1 || preflight.Issues[0].Code != IssueRollbackVersionMissing {
		t.Fatalf("issues = %+v，期望 rollback_version_missing", preflight.Issues)
	}
	if store.creates != 0 {
		t.Fatalf("缺少 rollback_version 不得创建计划，creates = %d", store.creates)
	}
}

func TestCreateRollbackRejectsUnknownSource(t *testing.T) {
	svc, store := newTestService(rollbackCandidates()...)
	seedRollbackSource(store, "0.4.6")

	_, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: "missing"})
	if !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("err = %v，期望 inventory.ErrNotFound", err)
	}
}

func TestCreateRollbackWithoutVerifiedTargets(t *testing.T) {
	svc, store := newTestService(rollbackCandidates()...)
	seedRollbackSource(store, "0.4.6")

	_, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: "src-1"})
	if !errors.Is(err, ErrNoVerifiedTargets) {
		t.Fatalf("err = %v，期望 ErrNoVerifiedTargets", err)
	}
	if store.creates != 0 {
		t.Fatalf("没有 verified target 不得创建计划，creates = %d", store.creates)
	}
}

func TestCreateRollbackBuildsReversePlan(t *testing.T) {
	svc, store := newTestService(rollbackCandidates()...)
	src := seedRollbackSource(store, "0.4.6")
	store.rollbackTargets = verifiedRollbackTargets("ep-1")

	result, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: src.ID})
	if err != nil {
		t.Fatalf("Create(RollbackOf): %v", err)
	}
	created := result.Rollout
	if !created.Rollback || created.ParentRolloutID != src.ID ||
		created.TargetVersion != "0.4.6" || created.RollbackVersion != "0.5.0" {
		t.Fatalf("反向计划字段不正确: %+v", created)
	}
	if created.Status != inventory.RolloutActive || created.AutoAdvance ||
		created.FailureThreshold != src.FailureThreshold || created.CreatedBy != "admin" {
		t.Fatalf("反向计划状态/阈值/创建人应继承或固定: %+v", created)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	if len(waves) != 1 || waves[0].Seq != 1 || waves[0].Percent != 100 {
		t.Fatalf("反向计划必须只有一个 100%% 波次: %+v", waves)
	}
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{})
	if len(targets) != 1 || targets[0].EndpointID != "ep-1" ||
		targets[0].Status != inventory.RolloutTargetPending || targets[0].FromVersion != "0.5.0" {
		t.Fatalf("反向计划 target 不正确: %+v", targets)
	}
	if result.ExcludedTargets != 0 {
		t.Fatalf("ExcludedTargets = %d，期望 0", result.ExcludedTargets)
	}
	// 源计划状态不得被隐式改写。
	source, err := store.GetRollout(context.Background(), "org-1", src.ID)
	if err != nil || source.Status != inventory.RolloutCompleted {
		t.Fatalf("源计划状态被改写: %+v, err = %v", source, err)
	}
}

func TestCreateRollbackReportsExcludedTargets(t *testing.T) {
	svc, store := newTestService(rollbackCandidates()...)
	src := seedRollbackSource(store, "0.4.6")
	// 存储层已排除已撤销/卸载与已在回滚版本的 target，只返回可回滚集合。
	store.rollbackTargets = verifiedRollbackTargets("ep-1")
	store.rollbackExcluded = 2

	result, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: src.ID})
	if err != nil {
		t.Fatalf("Create(RollbackOf): %v", err)
	}
	if result.ExcludedTargets != 2 {
		t.Fatalf("ExcludedTargets = %d，期望 2", result.ExcludedTargets)
	}
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", result.Rollout.ID, inventory.RolloutTargetFilter{})
	if len(targets) != 1 || targets[0].EndpointID != "ep-1" {
		t.Fatalf("被排除的 target 不应进入反向计划: %+v", targets)
	}
}

// 未上报 agent:upgrade_offer_v2 的端点无法接收降级 offer，必须被排除出反向
// 计划，否则计划永远无法完成；排除数计入审计。
func TestCreateRollbackExcludesEndpointsWithoutOfferV2Capability(t *testing.T) {
	v2 := []inventory.Capability{{Capability: capabilityUpgradeOfferV2, State: "supported"}}
	endpoints := []inventory.Endpoint{
		{ID: "ep-1", Hostname: "host-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0", Capabilities: v2},
		{ID: "ep-2", Hostname: "host-2", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0",
			Capabilities: []inventory.Capability{{Capability: capabilityUpgradeOfferV2, State: "unsupported"}}},
	}
	svc, store := newTestService(endpoints...)
	src := seedRollbackSource(store, "0.4.6")
	store.rollbackTargets = verifiedRollbackTargets("ep-1", "ep-2")

	result, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: src.ID})
	if err != nil {
		t.Fatalf("Create(RollbackOf): %v", err)
	}
	if result.CapabilityExcludedTargets != 1 || result.ExcludedTargets != 1 {
		t.Fatalf("排除统计 = capability %d / total %d，期望 1/1",
			result.CapabilityExcludedTargets, result.ExcludedTargets)
	}
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", result.Rollout.ID, inventory.RolloutTargetFilter{})
	if len(targets) != 1 || targets[0].EndpointID != "ep-1" {
		t.Fatalf("缺少 v2 能力的端点不得进入反向计划: %+v", targets)
	}
}

func TestCreateRollbackFailsWhenNoEndpointSupportsOfferV2(t *testing.T) {
	endpoints := []inventory.Endpoint{
		{ID: "ep-1", Hostname: "host-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0"},
	}
	svc, store := newTestService(endpoints...)
	seedRollbackSource(store, "0.4.6")
	store.rollbackTargets = verifiedRollbackTargets("ep-1")

	_, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: "src-1"})
	if !errors.Is(err, ErrNoVerifiedTargets) {
		t.Fatalf("err = %v，期望 ErrNoVerifiedTargets", err)
	}
	if store.creates != 0 {
		t.Fatalf("无可投递回滚端点时不得创建计划，creates = %d", store.creates)
	}
}

func TestCreateRollbackReturnsPreflightIssuesUnchanged(t *testing.T) {
	// linux/amd64 端点没有 0.4.6 制品：反向计划必须原样返回预检问题。
	svc, store := newTestService(inventory.Endpoint{
		ID: "ep-linux", Hostname: "host-linux", OS: "linux", Architecture: "amd64", AgentVersion: "0.5.0",
		Capabilities: []inventory.Capability{{Capability: capabilityUpgradeOfferV2, State: "supported"}},
	})
	seedRollbackSource(store, "0.4.6")
	store.rollbackTargets = []inventory.RolloutTarget{{
		EndpointID: "ep-linux", OS: "linux", Arch: "amd64",
		FromVersion: "0.5.0", Status: inventory.RolloutTargetVerified,
	}}

	_, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: "src-1"})
	var preflight *PreflightError
	if !errors.As(err, &preflight) {
		t.Fatalf("err = %v，期望 PreflightError", err)
	}
	codes := map[IssueCode]bool{}
	for _, issue := range preflight.Issues {
		codes[issue.Code] = true
	}
	if !codes[IssueArtifactMissing] || !codes[IssueRollbackVersionMissing] {
		t.Fatalf("issues = %+v，期望包含 artifact_missing 与 rollback_version_missing", preflight.Issues)
	}
	if store.creates != 0 {
		t.Fatalf("预检失败不得创建计划，creates = %d", store.creates)
	}
}

func TestCreateRollbackRejectsMissingEndpoints(t *testing.T) {
	svc, store := newTestService(rollbackCandidates()...)
	seedRollbackSource(store, "0.4.6")
	// ep-9 已不存在：endpoints scope 数量与请求 ID 数不一致。
	store.rollbackTargets = verifiedRollbackTargets("ep-1", "ep-9")

	_, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: "src-1"})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("err = %v，期望 ErrInvalidInput", err)
	}
	if store.creates != 0 {
		t.Fatalf("端点缺失不得创建计划，creates = %d", store.creates)
	}
}

// storeWithoutRollback 隐藏 RollbackStore 能力，模拟未装配回滚存储的部署。
type storeWithoutRollback struct{ Store }

func TestCreateRollbackWithoutRollbackStore(t *testing.T) {
	plain := newFakeStore(rollbackCandidates()...)
	seedRollbackSource(plain, "0.4.6")
	svc := NewService(storeWithoutRollback{Store: plain}, testLoader())

	_, err := svc.Create(context.Background(), "org-1", "admin", CreateInput{RollbackOf: "src-1"})
	if !errors.Is(err, ErrRollbackUnavailable) {
		t.Fatalf("err = %v，期望 ErrRollbackUnavailable", err)
	}
}
