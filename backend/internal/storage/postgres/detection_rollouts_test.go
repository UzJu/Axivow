package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func rolloutTestSetup(t *testing.T) (*Store, context.Context, string) {
	t.Helper()
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-rollouts", "admin")
	return store, ctx, orgID
}

func upsertRollout(t *testing.T, store *Store, ctx context.Context, orgID string, rollout detection.Rollout) detection.Rollout {
	t.Helper()
	saved, err := store.UpsertDetectionRollout(ctx, orgID, rollout)
	if err != nil {
		t.Fatalf("UpsertDetectionRollout: %v", err)
	}
	return saved
}

func TestDetectionRolloutUpsertAndList(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	saved := upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID:    "exp-1",
		ScopeKind:       detection.ScopeOrganization,
		Arm:             detection.ArmCanary,
		Percentage:      25,
		OperatingPoint:  "op-1",
		PlanOverrides:   map[string]any{"max_findings": 4},
		AlertProjection: detection.AlertProjectionCountOnly,
		Enabled:         true,
		EffectiveFrom:   from,
		CreatedBy:       "admin",
	})
	if saved.ID == "" || saved.CreatedAt.IsZero() {
		t.Fatalf("upsert 未返回持久化行: %+v", saved)
	}
	if saved.Arm != detection.ArmCanary || saved.Percentage != 25 || saved.OperatingPoint != "op-1" {
		t.Fatalf("字段未正确保存: %+v", saved)
	}
	// plan_overrides round-trips through jsonb, so numbers decode as float64.
	if got, ok := saved.PlanOverrides["max_findings"].(float64); !ok || got != 4 {
		t.Fatalf("plan_overrides 未正确往返: %#v", saved.PlanOverrides)
	}

	// The unique key (org, experiment, scope_kind, scope_value) updates in place.
	updated := upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID:    "exp-1",
		ScopeKind:       detection.ScopeOrganization,
		Arm:             detection.ArmShadow,
		Percentage:      0,
		AlertProjection: detection.AlertProjectionOff,
		Enabled:         true,
		EffectiveFrom:   from,
	})
	if updated.ID != saved.ID {
		t.Fatalf("同一 scope 的 upsert 应更新原行: %s != %s", updated.ID, saved.ID)
	}

	items, err := store.ListDetectionRollouts(ctx, orgID, "exp-1")
	if err != nil {
		t.Fatalf("ListDetectionRollouts: %v", err)
	}
	if len(items) != 1 || items[0].Arm != detection.ArmShadow {
		t.Fatalf("list 结果不符合预期: %+v", items)
	}

	other := upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID:    "exp-2",
		ScopeKind:       detection.ScopeEndpoint,
		ScopeValue:      "endpoint-1",
		Arm:             detection.ArmCanary,
		Percentage:      50,
		AlertProjection: detection.AlertProjectionOn,
		Enabled:         true,
		EffectiveFrom:   from,
	})
	if other.ScopeKind != detection.ScopeEndpoint || other.ScopeValue != "endpoint-1" {
		t.Fatalf("endpoint scope 保存失败: %+v", other)
	}
	all, err := store.ListDetectionRollouts(ctx, orgID, "")
	if err != nil || len(all) != 2 {
		t.Fatalf("全量 list 应为 2 行: len=%d err=%v", len(all), err)
	}
	if all[0].ExperimentID != "exp-1" || all[1].ExperimentID != "exp-2" {
		t.Fatalf("list 未按 experiment 排序: %+v", all)
	}
}

func TestDetectionRolloutEffectiveWindow(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	from := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID:    "exp-1",
		ScopeKind:       detection.ScopeOrganization,
		Arm:             detection.ArmCanary,
		Percentage:      100,
		AlertProjection: detection.AlertProjectionOn,
		Enabled:         true,
		EffectiveFrom:   from,
		EffectiveTo:     &to,
	})

	lookup := func(at time.Time, scopeKind, scopeValue string) bool {
		rollout, found, err := store.GetEffectiveRollout(ctx, orgID, "exp-1", scopeKind, scopeValue, at)
		if err != nil {
			t.Fatalf("GetEffectiveRollout: %v", err)
		}
		if found && rollout.Arm != detection.ArmCanary {
			t.Fatalf("返回了错误的 rollout: %+v", rollout)
		}
		return found
	}
	if lookup(from.Add(-time.Minute), "organization", "") {
		t.Fatalf("生效前不应返回 rollout")
	}
	if !lookup(from, "organization", "") {
		t.Fatalf("effective_from 当刻应生效")
	}
	if !lookup(from.Add(30*time.Minute), "organization", orgID) {
		t.Fatalf("organization scope 应忽略 scope_value 并按组织匹配")
	}
	if lookup(to, "organization", "") {
		t.Fatalf("effective_to 当刻应视为已结束（半开区间）")
	}

	upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID:    "exp-1",
		ScopeKind:       detection.ScopeOrganization,
		Arm:             detection.ArmCanary,
		Percentage:      100,
		AlertProjection: detection.AlertProjectionOn,
		Enabled:         false,
		EffectiveFrom:   from,
	})
	if lookup(from.Add(time.Minute), "organization", "") {
		t.Fatalf("disabled rollout 不应生效")
	}
}

func TestDetectionRolloutScopePriority(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	from := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	at := from.Add(time.Minute)

	levels := []detection.Rollout{
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeOrganization, Arm: detection.ArmShadow, Enabled: true},
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeAgentProduct, ScopeValue: "claude-code", Arm: detection.ArmCanary, Percentage: 100, Enabled: true},
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeSurface, ScopeValue: "cli", Arm: detection.ArmPrimary, Enabled: true},
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeEndpoint, ScopeValue: "endpoint-1", Arm: detection.ArmControlNoAlert, Enabled: true},
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeDeviceGroup, ScopeValue: "dg-1", Arm: detection.ArmShadow, Enabled: true},
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeSessionBucket, ScopeValue: "42", Arm: detection.ArmPrimary, Enabled: true},
	}
	for _, level := range levels {
		level.AlertProjection = detection.AlertProjectionOn
		level.EffectiveFrom = from
		upsertRollout(t, store, ctx, orgID, level)
	}

	scope := RolloutScope{
		AgentProduct: "claude-code", Surface: "cli", EndpointID: "endpoint-1",
		DeviceGroup: "dg-1", SessionBucket: "42",
	}
	resolve := func() (detection.Rollout, bool) {
		rollout, found, err := store.ResolveEffectiveRollout(ctx, orgID, "exp-1", scope, at)
		if err != nil {
			t.Fatalf("ResolveEffectiveRollout: %v", err)
		}
		return rollout, found
	}

	want := []detection.Arm{
		detection.ArmShadow,         // organization
		detection.ArmCanary,         // agent_product
		detection.ArmPrimary,        // surface
		detection.ArmControlNoAlert, // endpoint
		detection.ArmShadow,         // device_group
		detection.ArmPrimary,        // session_bucket
	}
	for index, arm := range want {
		rollout, found := resolve()
		if !found || rollout.Arm != arm {
			t.Fatalf("第 %d 层优先级错误: found=%v rollout=%+v，期望 %s", index, found, rollout, arm)
		}
		// Disable the winning level so the next priority becomes effective.
		level := levels[index]
		level.Enabled = false
		level.EffectiveFrom = from
		level.AlertProjection = detection.AlertProjectionOn
		upsertRollout(t, store, ctx, orgID, level)
	}
	if rollout, found := resolve(); found {
		t.Fatalf("全部层级 disabled 后不应返回 rollout: %+v", rollout)
	}
}

func TestDetectionRolloutOrganizationIsolation(t *testing.T) {
	store, ctx, orgA := rolloutTestSetup(t)
	orgB := "00000000-0000-4000-8000-000000000002"
	bootstrapOrg(ctx, t, store, orgB, "org-rollouts-b", "admin")
	from := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	at := from.Add(time.Minute)

	upsertRollout(t, store, ctx, orgA, detection.Rollout{
		ExperimentID:    "exp-1",
		ScopeKind:       detection.ScopeEndpoint,
		ScopeValue:      "endpoint-1",
		Arm:             detection.ArmCanary,
		Percentage:      100,
		AlertProjection: detection.AlertProjectionOn,
		Enabled:         true,
		EffectiveFrom:   from,
	})
	if _, found, err := store.GetEffectiveRollout(ctx, orgB, "exp-1", "endpoint", "endpoint-1", at); err != nil || found {
		t.Fatalf("跨组织不应读到 rollout: found=%v err=%v", found, err)
	}
	items, err := store.ListDetectionRollouts(ctx, orgB, "")
	if err != nil || len(items) != 0 {
		t.Fatalf("跨组织 list 应为空: len=%d err=%v", len(items), err)
	}

	upsertRollout(t, store, ctx, orgB, detection.Rollout{
		ExperimentID:    "exp-1",
		ScopeKind:       detection.ScopeEndpoint,
		ScopeValue:      "endpoint-1",
		Arm:             detection.ArmShadow,
		AlertProjection: detection.AlertProjectionCountOnly,
		Enabled:         true,
		EffectiveFrom:   from,
	})
	rolloutA, found, err := store.GetEffectiveRollout(ctx, orgA, "exp-1", "endpoint", "endpoint-1", at)
	if err != nil || !found || rolloutA.Arm != detection.ArmCanary {
		t.Fatalf("组织 A 的 rollout 被组织 B 覆盖: %+v found=%v err=%v", rolloutA, found, err)
	}
	rolloutB, found, err := store.GetEffectiveRollout(ctx, orgB, "exp-1", "endpoint", "endpoint-1", at)
	if err != nil || !found || rolloutB.Arm != detection.ArmShadow {
		t.Fatalf("组织 B 的 rollout 读取失败: %+v found=%v err=%v", rolloutB, found, err)
	}
}

func TestDetectionRolloutGetEffectiveRequiresExactNonOrganizationScope(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	from := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	at := from.Add(time.Minute)
	upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID:    "exp-1",
		ScopeKind:       detection.ScopeDeviceGroup,
		ScopeValue:      "dg-1",
		Arm:             detection.ArmShadow,
		AlertProjection: detection.AlertProjectionCountOnly,
		Enabled:         true,
		EffectiveFrom:   from,
	})
	if _, found, err := store.GetEffectiveRollout(ctx, orgID, "exp-1", "device_group", "dg-2", at); err != nil || found {
		t.Fatalf("不同 scope_value 不应命中: found=%v err=%v", found, err)
	}
	rollout, found, err := store.GetEffectiveRollout(ctx, orgID, "exp-1", "device_group", "dg-1", at)
	if err != nil || !found || rollout.Arm != detection.ArmShadow {
		t.Fatalf("精确 scope 应命中: %+v found=%v err=%v", rollout, found, err)
	}
}
