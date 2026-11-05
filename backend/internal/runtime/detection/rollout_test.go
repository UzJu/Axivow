package detection

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func rolloutFor(arm Arm, percentage int) *Rollout {
	return &Rollout{
		ExperimentID:    "exp-1",
		ScopeKind:       ScopeOrganization,
		Arm:             arm,
		Percentage:      percentage,
		AlertProjection: AlertProjectionOn,
		Enabled:         true,
	}
}

func sessionWithBucket(t *testing.T, orgID, experimentID string, match func(int) bool) (string, int) {
	t.Helper()
	for index := 0; index < 20000; index++ {
		candidate := fmt.Sprintf("sess-%d", index)
		bucket := StableBucket(orgID, candidate, experimentID)
		if match(bucket) {
			return candidate, bucket
		}
	}
	t.Fatalf("未找到满足条件的分桶")
	return "", 0
}

func TestStableBucketDeterministicVectors(t *testing.T) {
	vectors := []struct {
		orgID, sessionID, experimentID string
		want                           int
	}{
		{"org-1", "sess-a", "exp-1", 92},
		{"org-1", "sess-b", "exp-1", 69},
		{"00000000-0000-4000-8000-000000000001", "native-1", "exp-1", 28},
	}
	for _, vector := range vectors {
		got := StableBucket(vector.orgID, vector.sessionID, vector.experimentID)
		if got != vector.want {
			t.Fatalf("bucket(%q,%q,%q)=%d，期望 %d", vector.orgID, vector.sessionID, vector.experimentID, got, vector.want)
		}
		if repeat := StableBucket(vector.orgID, vector.sessionID, vector.experimentID); repeat != got {
			t.Fatalf("同一输入分桶不稳定: %d != %d", got, repeat)
		}
	}
}

func TestStableBucketDistributionAndDimensions(t *testing.T) {
	seen := map[int]bool{}
	for index := 0; index < 200; index++ {
		bucket := StableBucket("org-1", fmt.Sprintf("session-%d", index), "exp-1")
		if bucket < 0 || bucket > 99 {
			t.Fatalf("分桶越界: %d", bucket)
		}
		seen[bucket] = true
	}
	if len(seen) < 30 {
		t.Fatalf("200 个会话只落在 %d 个分桶，分布异常", len(seen))
	}
	base := StableBucket("org-1", "session-1", "exp-1")
	if StableBucket("org-2", "session-1", "exp-1") == base &&
		StableBucket("org-1", "session-2", "exp-1") == base &&
		StableBucket("org-1", "session-1", "exp-2") == base {
		t.Fatalf("org/session/experiment 任一维度变化后分桶仍相同，键未包含全部维度")
	}
}

func TestResolveArmDefaultBehavior(t *testing.T) {
	at := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	disabled := rolloutFor(ArmCanary, 100)
	disabled.Enabled = false
	notYet := rolloutFor(ArmCanary, 100)
	notYet.EffectiveFrom = at.Add(time.Hour)
	expiredTo := at.Add(-time.Minute)
	expired := rolloutFor(ArmCanary, 100)
	expired.EffectiveFrom = at.Add(-2 * time.Hour)
	expired.EffectiveTo = &expiredTo

	cases := map[string]*Rollout{
		"no_rollout": nil,
		"disabled":   disabled,
		"not_yet":    notYet,
		"expired":    expired,
	}
	for name, rollout := range cases {
		decision := ResolveArm(ResolveInput{
			OrganizationID: "org-1", NativeSessionID: "sess-a", Rollout: rollout, Now: at,
		})
		if decision.Arm != ArmPrimary || decision.Source != DecisionSourceDefault {
			t.Fatalf("%s: 默认行为应为 primary/default，得到 %+v", name, decision)
		}
		if !decision.WouldAlert || !decision.WouldBlock || decision.AlertProjection != AlertProjectionOn {
			t.Fatalf("%s: 默认行为应保持告警与执行，得到 %+v", name, decision)
		}
		if decision.ExperimentID != "" {
			t.Fatalf("%s: 默认行为不应带 experiment_id，得到 %q", name, decision.ExperimentID)
		}
	}
}

func TestResolveArmControlNoAlertNeverAlerts(t *testing.T) {
	at := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	rollout := rolloutFor(ArmControlNoAlert, 100)
	rollout.AlertProjection = AlertProjectionOn // must be forced to off
	decision := ResolveArm(ResolveInput{
		OrganizationID: "org-1", NativeSessionID: "sess-a", Rollout: rollout, Now: at,
	})
	if decision.Arm != ArmControlNoAlert {
		t.Fatalf("arm=%s，期望 control_no_alert", decision.Arm)
	}
	if decision.WouldAlert {
		t.Fatalf("control_no_alert 不得产生告警: %+v", decision)
	}
	if decision.WouldBlock {
		t.Fatalf("control_no_alert 不得阻断: %+v", decision)
	}
	if decision.AlertProjection != AlertProjectionOff {
		t.Fatalf("control_no_alert 的告警投影必须为 off，得到 %s", decision.AlertProjection)
	}
	if decision.ExperimentID != "exp-1" || decision.Source != DecisionSourceRollout {
		t.Fatalf("control_no_alert 应保留实验归属: %+v", decision)
	}
}

func TestResolveArmShadowMarksWouldBlockWithoutAlert(t *testing.T) {
	at := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	rollout := rolloutFor(ArmShadow, 100)
	decision := ResolveArm(ResolveInput{
		OrganizationID: "org-1", NativeSessionID: "sess-a", Rollout: rollout, Now: at,
	})
	if decision.Arm != ArmShadow {
		t.Fatalf("arm=%s，期望 shadow", decision.Arm)
	}
	if decision.WouldAlert {
		t.Fatalf("shadow 不得产生真实告警: %+v", decision)
	}
	if !decision.WouldBlock {
		t.Fatalf("shadow 必须标记 would_block: %+v", decision)
	}
	if decision.AlertProjection != AlertProjectionCountOnly {
		t.Fatalf("shadow 默认投影应为 count_only，得到 %s", decision.AlertProjection)
	}
	rollout.AlertProjection = AlertProjectionOff
	decision = ResolveArm(ResolveInput{
		OrganizationID: "org-1", NativeSessionID: "sess-a", Rollout: rollout, Now: at,
	})
	if decision.AlertProjection != AlertProjectionOff || decision.WouldAlert {
		t.Fatalf("shadow 显式 off 时应保持 off: %+v", decision)
	}
}

func TestResolveArmCanaryPercentageBoundaries(t *testing.T) {
	at := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	orgID, experimentID := "org-1", "exp-1"

	zeroSession, zeroBucket := sessionWithBucket(t, orgID, experimentID, func(bucket int) bool { return bucket == 0 })
	if zeroBucket != 0 {
		t.Fatalf("测试前置条件失败")
	}
	resolve := func(sessionID string, percentage int) RolloutDecision {
		return ResolveArm(ResolveInput{
			OrganizationID: orgID, NativeSessionID: sessionID,
			Rollout: rolloutFor(ArmCanary, percentage), Now: at,
		})
	}

	if decision := resolve(zeroSession, 0); decision.WouldBlock {
		t.Fatalf("percentage=0 时 canary 不得命中: %+v", decision)
	}
	if decision := resolve(zeroSession, 1); !decision.WouldBlock {
		t.Fatalf("bucket=0 时 percentage=1 应命中: %+v", decision)
	}
	if decision := resolve(zeroSession, 1); decision.Arm != ArmCanary || !decision.WouldAlert {
		t.Fatalf("canary 应保持告警: %+v", decision)
	}

	below99, belowBucket := sessionWithBucket(t, orgID, experimentID, func(bucket int) bool { return bucket == 98 })
	at99, atBucket := sessionWithBucket(t, orgID, experimentID, func(bucket int) bool { return bucket == 99 })
	if belowBucket != 98 || atBucket != 99 {
		t.Fatalf("测试前置条件失败")
	}
	if decision := resolve(below99, 99); !decision.WouldBlock {
		t.Fatalf("bucket=98 时 percentage=99 应命中: %+v", decision)
	}
	if decision := resolve(at99, 99); decision.WouldBlock {
		t.Fatalf("bucket=99 时 percentage=99 不应命中: %+v", decision)
	}
	if decision := resolve(at99, 100); !decision.WouldBlock {
		t.Fatalf("percentage=100 时全部命中: %+v", decision)
	}
}

func TestResolveArmCanaryIsStablePerSession(t *testing.T) {
	at := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	rollout := rolloutFor(ArmCanary, 92)
	first := ResolveArm(ResolveInput{
		OrganizationID: "org-1", NativeSessionID: "sess-a", Rollout: rollout, Now: at,
	})
	if first.Bucket != 92 || first.WouldBlock {
		t.Fatalf("sess-a 分桶应为 92 且不命中: %+v", first)
	}
	for index := 0; index < 5; index++ {
		repeat := ResolveArm(ResolveInput{
			OrganizationID: "org-1", NativeSessionID: "sess-a", Rollout: rollout, Now: at.Add(time.Duration(index) * time.Minute),
		})
		if repeat.Bucket != first.Bucket || repeat.WouldBlock != first.WouldBlock {
			t.Fatalf("同一会话跨事件分桶/命中不稳定: %+v vs %+v", first, repeat)
		}
	}
	other := ResolveArm(ResolveInput{
		OrganizationID: "org-1", NativeSessionID: "sess-b", Rollout: rollout, Now: at,
	})
	if other.Bucket != 69 || !other.WouldBlock {
		t.Fatalf("sess-b 分桶应为 69 且命中: %+v", other)
	}
}

func TestResolveArmPrimaryIgnoresBucket(t *testing.T) {
	at := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	for _, percentage := range []int{0, 1, 99, 100} {
		decision := ResolveArm(ResolveInput{
			OrganizationID: "org-1", NativeSessionID: "sess-a",
			Rollout: rolloutFor(ArmPrimary, percentage), Now: at,
		})
		if decision.Arm != ArmPrimary || !decision.WouldAlert || !decision.WouldBlock {
			t.Fatalf("primary 不受 bucket/percentage 影响: %+v", decision)
		}
	}
}

func TestRolloutValidate(t *testing.T) {
	valid := Rollout{
		ExperimentID: "exp-1", ScopeKind: ScopeOrganization,
		Arm: ArmCanary, Percentage: 10, AlertProjection: AlertProjectionOn, Enabled: true,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("有效 rollout 校验失败: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*Rollout)
	}{
		{"missing_experiment", func(r *Rollout) { r.ExperimentID = " " }},
		{"bad_scope", func(r *Rollout) { r.ScopeKind = "planet" }},
		{"missing_scope_value", func(r *Rollout) { r.ScopeKind = ScopeEndpoint }},
		{"bad_arm", func(r *Rollout) { r.Arm = "turbo" }},
		{"bad_percentage", func(r *Rollout) { r.Percentage = 101 }},
		{"bad_projection", func(r *Rollout) { r.AlertProjection = "loud" }},
		{"bucket_start_negative", func(r *Rollout) { r.BucketStart = -1 }},
		{"bucket_end_over_99", func(r *Rollout) { r.BucketEnd = 100 }},
		{"bucket_start_after_end", func(r *Rollout) { r.BucketStart = 60; r.BucketEnd = 40 }},
		{"bad_window", func(r *Rollout) {
			from := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
			to := from.Add(-time.Minute)
			r.EffectiveFrom = from
			r.EffectiveTo = &to
		}},
	}
	for _, testCase := range cases {
		candidate := valid
		testCase.mutate(&candidate)
		if err := candidate.Validate(); err == nil {
			t.Fatalf("%s: 期望校验失败", testCase.name)
		}
	}
}

func TestBucketRangesOverlap(t *testing.T) {
	cases := []struct {
		name                       string
		aStart, aEnd, bStart, bEnd int
		want                       bool
	}{
		{"disjoint", 0, 24, 25, 49, false},
		{"same_edge", 0, 25, 25, 49, true},
		{"nested", 10, 20, 0, 99, true},
		{"identical", 0, 99, 0, 99, true},
	}
	for _, tc := range cases {
		if got := BucketRangesOverlap(tc.aStart, tc.aEnd, tc.bStart, tc.bEnd); got != tc.want {
			t.Fatalf("%s: overlap = %v，期望 %v", tc.name, got, tc.want)
		}
	}
}

// TestSelectBucketRolloutMultiArm verifies that multiple arms in the same scope
// are distinguished by their bucket range, and that a bucket covered by two
// rows at the same scope priority is an explicit error.
func TestSelectBucketRolloutMultiArm(t *testing.T) {
	control := Rollout{ID: "r-control", ScopeKind: ScopeOrganization, Arm: ArmControlNoAlert, BucketStart: 0, BucketEnd: 49}
	shadow := Rollout{ID: "r-shadow", ScopeKind: ScopeOrganization, Arm: ArmShadow, BucketStart: 50, BucketEnd: 99}
	endpoint := Rollout{ID: "r-endpoint", ScopeKind: ScopeEndpoint, Arm: ArmPrimary, BucketStart: 0, BucketEnd: 99}
	candidates := []Rollout{control, shadow, endpoint}

	rollout, found, err := SelectBucketRollout(candidates, 10)
	if err != nil || !found || rollout.ID != "r-control" {
		t.Fatalf("bucket 10 应命中 control: %+v found=%v err=%v", rollout, found, err)
	}
	rollout, found, err = SelectBucketRollout(candidates, 60)
	if err != nil || !found || rollout.ID != "r-shadow" {
		t.Fatalf("bucket 60 应命中 shadow: %+v found=%v err=%v", rollout, found, err)
	}
	// A lower scope tier never overrides the winning higher tier.
	rollout, found, err = SelectBucketRollout(candidates, 0)
	if err != nil || !found || rollout.ID != "r-control" {
		t.Fatalf("organization 层应优先于 endpoint 层: %+v found=%v err=%v", rollout, found, err)
	}
	if _, found, err := SelectBucketRollout(candidates, 120); err != nil || found {
		t.Fatalf("越界 bucket 不应命中: found=%v err=%v", found, err)
	}

	ambiguous := []Rollout{control, {ID: "r-shadow-all", ScopeKind: ScopeOrganization, Arm: ArmShadow, BucketStart: 0, BucketEnd: 99}}
	if _, _, err := SelectBucketRollout(ambiguous, 10); !errors.Is(err, ErrRolloutAmbiguousBucket) {
		t.Fatalf("同一 bucket 命中多 arm 必须返回歧义错误: %v", err)
	}
}

func TestRolloutValidateRejectsCanaryThatNeverExecutes(t *testing.T) {
	rollout := Rollout{
		ExperimentID: "exp", ScopeKind: ScopeOrganization, ScopeValue: "",
		Arm: ArmCanary, Percentage: 25, BucketStart: 50, BucketEnd: 74,
	}
	if err := rollout.Validate(); err == nil {
		t.Fatal("canary percentage below bucket_start must be rejected")
	}
	rollout.Percentage = 100
	if err := rollout.Validate(); err != nil {
		t.Fatalf("canary percentage covering the bucket range should validate: %v", err)
	}
}
