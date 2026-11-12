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
