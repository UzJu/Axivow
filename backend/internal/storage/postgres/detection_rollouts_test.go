package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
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
		BucketStart:     0,
		BucketEnd:       49,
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
	if saved.BucketStart != 0 || saved.BucketEnd != 49 {
		t.Fatalf("bucket 范围未正确保存: %+v", saved)
	}
	// plan_overrides round-trips through jsonb, so numbers decode as float64.
	if got, ok := saved.PlanOverrides["max_findings"].(float64); !ok || got != 4 {
		t.Fatalf("plan_overrides 未正确往返: %#v", saved.PlanOverrides)
	}

	// The unique key (org, experiment, scope_kind, scope_value, arm) updates the
	// same arm in place.
	updated := upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID:    "exp-1",
		ScopeKind:       detection.ScopeOrganization,
		Arm:             detection.ArmCanary,
		BucketStart:     0,
		BucketEnd:       49,
		Percentage:      10,
		AlertProjection: detection.AlertProjectionOff,
		Enabled:         true,
		EffectiveFrom:   from,
	})
	if updated.ID != saved.ID {
		t.Fatalf("同一 arm 的 upsert 应更新原行: %s != %s", updated.ID, saved.ID)
	}
	if updated.Percentage != 10 {
		t.Fatalf("同一 arm 的 upsert 未更新字段: %+v", updated)
	}

	// A different arm in the same scope is a new row (bucket range disjoint).
	shadow := upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID:    "exp-1",
		ScopeKind:       detection.ScopeOrganization,
		Arm:             detection.ArmShadow,
		BucketStart:     50,
		BucketEnd:       99,
		AlertProjection: detection.AlertProjectionCountOnly,
		Enabled:         true,
		EffectiveFrom:   from,
	})
	if shadow.ID == saved.ID {
		t.Fatalf("不同 arm 必须共存为不同行: %+v", shadow)
	}

	items, err := store.ListDetectionRollouts(ctx, orgID, "exp-1")
	if err != nil {
		t.Fatalf("ListDetectionRollouts: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("同 scope 两个 arm 应返回 2 行: %+v", items)
	}

	other := upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID:    "exp-2",
		ScopeKind:       detection.ScopeEndpoint,
		ScopeValue:      "endpoint-1",
		Arm:             detection.ArmCanary,
		BucketStart:     0,
		BucketEnd:       99,
		Percentage:      50,
		AlertProjection: detection.AlertProjectionOn,
		Enabled:         true,
		EffectiveFrom:   from,
	})
	if other.ScopeKind != detection.ScopeEndpoint || other.ScopeValue != "endpoint-1" {
		t.Fatalf("endpoint scope 保存失败: %+v", other)
	}
	all, err := store.ListDetectionRollouts(ctx, orgID, "")
	if err != nil || len(all) != 3 {
		t.Fatalf("全量 list 应为 3 行: len=%d err=%v", len(all), err)
	}
	if all[0].ExperimentID != "exp-1" || all[1].ExperimentID != "exp-1" || all[2].ExperimentID != "exp-2" {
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
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeOrganization, Arm: detection.ArmShadow, BucketEnd: 99, Enabled: true},
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeAgentProduct, ScopeValue: "claude-code", Arm: detection.ArmCanary, BucketEnd: 99, Percentage: 100, Enabled: true},
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeSurface, ScopeValue: "cli", Arm: detection.ArmPrimary, BucketEnd: 99, Enabled: true},
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeEndpoint, ScopeValue: "endpoint-1", Arm: detection.ArmControlNoAlert, BucketEnd: 99, Enabled: true},
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeDeviceGroup, ScopeValue: "dg-1", Arm: detection.ArmShadow, BucketEnd: 99, Enabled: true},
		{ExperimentID: "exp-1", ScopeKind: detection.ScopeSessionBucket, ScopeValue: "42", Arm: detection.ArmPrimary, BucketEnd: 99, Enabled: true},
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

// TestDetectionRolloutMultiArmBucketResolution verifies that two arms in the
// same organization scope are distinguished by the session's stable bucket.
func TestDetectionRolloutMultiArmBucketResolution(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	from := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	at := from.Add(time.Minute)

	upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID: "exp-1", ScopeKind: detection.ScopeOrganization,
		Arm: detection.ArmControlNoAlert, BucketStart: 0, BucketEnd: 49,
		AlertProjection: detection.AlertProjectionOff, Enabled: true, EffectiveFrom: from,
	})
	upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID: "exp-1", ScopeKind: detection.ScopeOrganization,
		Arm: detection.ArmShadow, BucketStart: 50, BucketEnd: 99,
		AlertProjection: detection.AlertProjectionCountOnly, Enabled: true, EffectiveFrom: from,
	})

	resolve := func(bucket string) (detection.Rollout, bool, error) {
		return store.ResolveEffectiveRollout(ctx, orgID, "exp-1",
			RolloutScope{SessionBucket: bucket}, at)
	}
	low, found, err := resolve("10")
	if err != nil || !found || low.Arm != detection.ArmControlNoAlert {
		t.Fatalf("bucket 10 应命中 control: %+v found=%v err=%v", low, found, err)
	}
	high, found, err := resolve("60")
	if err != nil || !found || high.Arm != detection.ArmShadow {
		t.Fatalf("bucket 60 应命中 shadow: %+v found=%v err=%v", high, found, err)
	}
	if _, _, err := resolve(""); !errors.Is(err, detection.ErrRolloutSessionBucketInvalid) {
		t.Fatalf("缺少 stable bucket 必须显式报错: %v", err)
	}
}

// TestDetectionRolloutBucketOverlapRejected verifies that overlapping ranges in
// one experiment/scope cannot silently coexist, while disjoint ranges and
// same-arm range updates are accepted.
func TestDetectionRolloutBucketOverlapRejected(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	from := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)

	base := detection.Rollout{
		ExperimentID: "exp-1", ScopeKind: detection.ScopeOrganization,
		AlertProjection: detection.AlertProjectionOn, Enabled: true, EffectiveFrom: from,
	}
	control := base
	control.Arm = detection.ArmControlNoAlert
	control.BucketStart, control.BucketEnd = 0, 49
	upsertRollout(t, store, ctx, orgID, control)

	overlap := base
	overlap.Arm = detection.ArmShadow
	overlap.BucketStart, overlap.BucketEnd = 40, 99
	if _, err := store.UpsertDetectionRollout(ctx, orgID, overlap); !errors.Is(err, detection.ErrRolloutBucketOverlap) {
		t.Fatalf("重叠 bucket 必须返回 ErrRolloutBucketOverlap: %v", err)
	}

	disjoint := overlap
	disjoint.BucketStart, disjoint.BucketEnd = 50, 99
	saved := upsertRollout(t, store, ctx, orgID, disjoint)

	// Updating the same arm is allowed, but it must still not overlap another
	// arm's range.
	saved.BucketStart, saved.BucketEnd = 45, 60
	if _, err := store.UpsertDetectionRollout(ctx, orgID, saved); !errors.Is(err, detection.ErrRolloutBucketOverlap) {
		t.Fatalf("同 arm 更新到与其它 arm 重叠的范围也应拒绝: %v", err)
	}
	saved.BucketStart, saved.BucketEnd = 50, 60
	upsertRollout(t, store, ctx, orgID, saved)

	var count int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM runtime_detection_rollouts WHERE organization_id = $1`, orgID).Scan(&count); err != nil {
		t.Fatalf("count rollouts: %v", err)
	}
	if count != 2 {
		t.Fatalf("同 scope 应保留 control 与 shadow 两行，实际 %d", count)
	}
}

// TestDetectionRolloutUpsertWritesAuditEvent verifies the rollout upsert lands
// in the hash-chained audit_events ledger in the same transaction.
func TestDetectionRolloutUpsertWritesAuditEvent(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	from := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	saved := upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID: "exp-audit", ScopeKind: detection.ScopeOrganization,
		Arm: detection.ArmCanary, BucketStart: 0, BucketEnd: 49, Percentage: 25,
		AlertProjection: detection.AlertProjectionOn, Enabled: true,
		EffectiveFrom: from, CreatedBy: "operator-1",
	})

	entries, _, err := store.ListAuditEvents(ctx, orgID, audit.ListFilter{
		TargetType: "detection_rollout", TargetID: saved.ID, Limit: 10,
	})
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	entry, ok := findAuditAction(entries, "runtime.rollout.upsert")
	if !ok {
		t.Fatalf("缺少 runtime.rollout.upsert 审计事件: %+v", entries)
	}
	if entry.ActorType != "user" || entry.ActorID != "operator-1" ||
		entry.ActionVersion != detectionRolloutAuditVersion || entry.Outcome != audit.OutcomeSuccess {
		t.Fatalf("审计字段 = %+v", entry)
	}
	for key, want := range map[string]any{
		"experiment_id":    "exp-audit",
		"arm":              string(detection.ArmCanary),
		"scope_kind":       string(detection.ScopeOrganization),
		"percentage":       float64(25),
		"alert_projection": string(detection.AlertProjectionOn),
		"bucket_start":     float64(0),
		"bucket_end":       float64(49),
	} {
		if fmt.Sprint(entry.Payload[key]) != fmt.Sprint(want) {
			t.Fatalf("payload[%s] = %v，期望 %v", key, entry.Payload[key], want)
		}
	}

	verification, err := store.VerifyAuditChain(ctx, orgID, 1, 0)
	if err != nil || !verification.OK {
		t.Fatalf("审计链校验 = %+v err=%v", verification, err)
	}
}

// TestDetectionRolloutAuditFailureRollsBack verifies fail-closed behavior: an
// audit write failure rolls the rollout upsert back.
func TestDetectionRolloutAuditFailureRollsBack(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	failAuditInserts(t, store, true)
	defer failAuditInserts(t, store, false)

	_, err := store.UpsertDetectionRollout(ctx, orgID, detection.Rollout{
		ExperimentID: "exp-audit-fail", ScopeKind: detection.ScopeOrganization,
		Arm: detection.ArmShadow, BucketStart: 0, BucketEnd: 99,
		AlertProjection: detection.AlertProjectionCountOnly, Enabled: true,
		CreatedBy: "operator-1",
	})
	if err == nil {
		t.Fatal("审计写入失败时 UpsertDetectionRollout 必须返回错误")
	}
	var count int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM runtime_detection_rollouts WHERE organization_id = $1`, orgID).Scan(&count); err != nil {
		t.Fatalf("count rollouts: %v", err)
	}
	if count != 0 {
		t.Fatalf("审计失败后灰度配置不应落库，实际 %d 行", count)
	}
	head, err := store.AuditChainHead(ctx, orgID)
	if err != nil {
		t.Fatalf("AuditChainHead: %v", err)
	}
	if head.NextSeq != 1 || head.LastHash != "" {
		t.Fatalf("审计失败后链头不应推进，实际 %+v", head)
	}
}
