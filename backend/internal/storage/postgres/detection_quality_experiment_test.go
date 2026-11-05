package postgres

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func TestListActiveExperimentsOrdersByEffectiveFromThenID(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	now := time.Date(2026, 11, 5, 3, 0, 0, 0, time.UTC)

	from := func(delta time.Duration) time.Time { return now.Add(delta) }
	upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID: "exp-old", ScopeKind: detection.ScopeOrganization,
		Arm: detection.ArmShadow, AlertProjection: detection.AlertProjectionCountOnly,
		Enabled: true, EffectiveFrom: from(-2 * time.Hour),
	})
	upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID: "exp-new", ScopeKind: detection.ScopeOrganization,
		Arm: detection.ArmCanary, Percentage: 10, AlertProjection: detection.AlertProjectionOn,
		Enabled: true, EffectiveFrom: from(-time.Hour),
	})
	upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID: "exp-disabled", ScopeKind: detection.ScopeOrganization,
		Arm: detection.ArmPrimary, AlertProjection: detection.AlertProjectionOn,
		Enabled: false, EffectiveFrom: from(-30 * time.Minute),
	})
	expiredTo := from(-30 * time.Minute)
	upsertRollout(t, store, ctx, orgID, detection.Rollout{
		ExperimentID: "exp-expired", ScopeKind: detection.ScopeOrganization,
		Arm: detection.ArmPrimary, AlertProjection: detection.AlertProjectionOn,
		Enabled: true, EffectiveFrom: from(-3 * time.Hour), EffectiveTo: &expiredTo,
	})

	experiments, err := store.ListActiveExperiments(ctx, orgID, now)
	if err != nil {
		t.Fatalf("ListActiveExperiments: %v", err)
	}
	if len(experiments) != 2 || experiments[0] != "exp-new" || experiments[1] != "exp-old" {
		t.Fatalf("活动实验排序/窗口错误: %+v", experiments)
	}
}

func TestDetectionQualityByArmCountsControlAlertsAsZero(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 5, 4, 0, 0, 0, time.UTC)
	sessionID := ensureExperimentSession(t, store, ctx, orgID, endpoint.ID, "quality-exp", at)

	control := experimentFinding("det-quality-control", orgID, sessionID, at)
	control.Arm = "control_no_alert"
	control.LastSeen = at
	if _, err := store.UpsertFinding(ctx, control); err != nil {
		t.Fatalf("UpsertFinding control: %v", err)
	}
	primary := experimentFinding("det-quality-primary", orgID, sessionID, at)
	primary.Arm = "primary"
	primary.LastSeen = at
	if _, err := store.UpsertFinding(ctx, primary); err != nil {
		t.Fatalf("UpsertFinding primary: %v", err)
	}
	alert := experimentAlert(orgID, "quality|primary", "exp-1", "primary", at)
	alert.Scope.EndpointID = endpoint.ID
	alert.Scope.AgentProduct = "claude-code"
	if _, err := store.UpsertAlert(ctx, orgID, alert); err != nil {
		t.Fatalf("UpsertAlert: %v", err)
	}

	groups, err := store.DetectionQualityByArm(ctx, orgID, DetectionQualityQuery{
		Since: at.Add(-time.Hour), ExperimentID: "exp-1", AgentProduct: "claude-code",
	})
	if err != nil {
		t.Fatalf("DetectionQualityByArm: %v", err)
	}
	byArm := map[string]DetectionQualityGroup{}
	for _, group := range groups {
		byArm[group.Arm] = group
	}
	controlGroup, ok := byArm["control_no_alert"]
	if !ok || controlGroup.Findings != 1 || controlGroup.Alerts != 0 {
		t.Fatalf("控制组必须可核对为零告警: %+v", groups)
	}
	primaryGroup, ok := byArm["primary"]
	if !ok || primaryGroup.Findings != 1 || primaryGroup.Alerts != 1 {
		t.Fatalf("实验组告警计数错误: %+v", groups)
	}

	filtered, err := store.DetectionQualityByArm(ctx, orgID, DetectionQualityQuery{
		Since: at.Add(-time.Hour), ExperimentID: "exp-1", AgentProduct: "cursor",
	})
	if err != nil || len(filtered) != 0 {
		t.Fatalf("product 过滤应返回空: %+v err=%v", filtered, err)
	}
}
