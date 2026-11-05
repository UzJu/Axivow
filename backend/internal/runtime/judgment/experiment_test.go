package judgment

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func rolloutDecision(arm detection.Arm, projection detection.AlertProjection, wouldBlock bool) detection.RolloutDecision {
	return detection.RolloutDecision{
		Arm:             arm,
		WouldAlert:      arm == detection.ArmCanary || arm == detection.ArmPrimary,
		WouldBlock:      wouldBlock,
		AlertProjection: projection,
		ExperimentID:    "exp-1",
		Source:          detection.DecisionSourceRollout,
	}
}

func TestApplyRolloutDecisionControlNeverAlertsOrBlocks(t *testing.T) {
	item := Judgment{Shadow: false, Enforceable: true, EffectiveAction: string(EffectiveBlock)}
	ApplyRolloutDecision(&item, rolloutDecision(detection.ArmControlNoAlert, detection.AlertProjectionOff, false))
	if !item.Shadow || item.Enforceable {
		t.Fatalf("control_no_alert 不得可执行: %+v", item)
	}
	if item.ExperimentID != "exp-1" || item.Arm != string(detection.ArmControlNoAlert) {
		t.Fatalf("control 仍应保留实验归属: %+v", item)
	}
	if item.AlertSuppressedReason != "control_no_alert" {
		t.Fatalf("control 必须显式说明不告警: %+v", item)
	}
}

func TestApplyRolloutDecisionShadowIsMarkerOnly(t *testing.T) {
	item := Judgment{Enforceable: true, EffectiveAction: string(EffectiveBlock)}
	ApplyRolloutDecision(&item, rolloutDecision(detection.ArmShadow, detection.AlertProjectionCountOnly, true))
	if !item.Shadow || item.Enforceable {
		t.Fatalf("shadow 不得产生可执行 block: %+v", item)
	}
	if !item.WouldBlock {
		t.Fatalf("shadow 必须保留 would_block 标记: %+v", item)
	}
	if item.AlertSuppressedReason != "" {
		t.Fatalf("shadow count_only 允许记录为非可执行告警: %+v", item)
	}
}

func TestApplyRolloutDecisionCanaryBucket(t *testing.T) {
	hit := Judgment{Enforceable: true}
	ApplyRolloutDecision(&hit, rolloutDecision(detection.ArmCanary, detection.AlertProjectionOn, true))
	if hit.Shadow || !hit.Enforceable {
		t.Fatalf("canary 命中分桶应保持可执行: %+v", hit)
	}

	miss := Judgment{Enforceable: true}
	ApplyRolloutDecision(&miss, rolloutDecision(detection.ArmCanary, detection.AlertProjectionOn, false))
	if miss.Enforceable {
		t.Fatalf("canary 未命中分桶不得执行: %+v", miss)
	}
	if miss.AlertSuppressedReason != "" {
		t.Fatalf("canary 未命中分桶仍应告警: %+v", miss)
	}
}

func TestApplyRolloutDecisionPrimaryAndNoExperiment(t *testing.T) {
	primary := Judgment{Enforceable: true}
	ApplyRolloutDecision(&primary, rolloutDecision(detection.ArmPrimary, detection.AlertProjectionOn, true))
	if primary.Shadow || !primary.Enforceable || primary.ExperimentID != "exp-1" || primary.Arm != "primary" {
		t.Fatalf("primary 应保持现有全量行为并带实验维度: %+v", primary)
	}

	unattributed := Judgment{Enforceable: true, ExperimentID: "keep-me"}
	ApplyRolloutDecision(&unattributed, detection.RolloutDecision{
		Arm: detection.ArmPrimary, WouldAlert: true, WouldBlock: true,
		AlertProjection: detection.AlertProjectionOn, Source: detection.DecisionSourceDefault,
	})
	if !unattributed.Enforceable || unattributed.ExperimentID != "keep-me" || unattributed.Arm != "" {
		t.Fatalf("无实验时必须保持现有 primary 行为且不改写归属: %+v", unattributed)
	}
}

func TestAlertSuppressedReasonProjectionTable(t *testing.T) {
	cases := []struct {
		name       string
		experiment string
		arm        detection.Arm
		projection detection.AlertProjection
		want       string
	}{
		{"no_experiment", "", "", "", ""},
		{"control", "exp-1", detection.ArmControlNoAlert, detection.AlertProjectionOff, "control_no_alert"},
		{"shadow_count_only", "exp-1", detection.ArmShadow, detection.AlertProjectionCountOnly, ""},
		{"shadow_off", "exp-1", detection.ArmShadow, detection.AlertProjectionOff, "alert_projection_off"},
		{"canary_on", "exp-1", detection.ArmCanary, detection.AlertProjectionOn, ""},
		{"canary_count_only", "exp-1", detection.ArmCanary, detection.AlertProjectionCountOnly, "alert_projection_count_only"},
		{"canary_off", "exp-1", detection.ArmCanary, detection.AlertProjectionOff, "alert_projection_off"},
		{"primary_on", "exp-1", detection.ArmPrimary, detection.AlertProjectionOn, ""},
		{"primary_count_only", "exp-1", detection.ArmPrimary, detection.AlertProjectionCountOnly, "alert_projection_count_only"},
		{"invalid_arm", "exp-1", detection.Arm("turbo"), detection.AlertProjectionOn, "experiment_arm_invalid"},
	}
	for _, testCase := range cases {
		got := AlertSuppressedReason(Judgment{
			ExperimentID: testCase.experiment, Arm: string(testCase.arm),
			AlertProjection: string(testCase.projection),
		})
		if got != testCase.want {
			t.Fatalf("%s: got %q want %q", testCase.name, got, testCase.want)
		}
	}
}

type rolloutFakeStore struct {
	*fakeJudgmentStore
	experiments []string
	rollouts    map[string]detection.Rollout
	listErr     error
	buckets     map[string]string
}

func (f *rolloutFakeStore) ListActiveExperiments(context.Context, string, time.Time) ([]string, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.experiments, nil
}

func (f *rolloutFakeStore) ResolveEffectiveRollout(_ context.Context, _ string, experimentID string,
	scope detection.RolloutScope, _ time.Time) (detection.Rollout, bool, error) {
	if f.buckets == nil {
		f.buckets = map[string]string{}
	}
	f.buckets[experimentID] = scope.SessionBucket
	rollout, ok := f.rollouts[experimentID]
	return rollout, ok, nil
}

func TestResolveSessionRolloutSelectsFirstActiveExperiment(t *testing.T) {
	store := &rolloutFakeStore{
		fakeJudgmentStore: &fakeJudgmentStore{},
		experiments:       []string{"exp-new", "exp-old"},
		rollouts: map[string]detection.Rollout{
			"exp-new": {ExperimentID: "exp-new", Arm: detection.ArmCanary, Percentage: 50,
				AlertProjection: detection.AlertProjectionOn, Enabled: true},
			"exp-old": {ExperimentID: "exp-old", Arm: detection.ArmShadow,
				AlertProjection: detection.AlertProjectionCountOnly, Enabled: true},
		},
	}
	runner := &Runner{Store: store, Now: func() time.Time { return time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC) }}
	decision := runner.ResolveSessionRollout(context.Background(), "org-1", detection.RolloutScope{
		AgentProduct: "claude-code",
	}, "sess-a")
	if decision.Source != detection.DecisionSourceRollout || decision.ExperimentID != "exp-new" ||
		decision.Arm != detection.ArmCanary {
		t.Fatalf("应选择排序最靠前的活动实验: %+v", decision)
	}
	wantBucket := strconv.Itoa(detection.StableBucket("org-1", "sess-a", "exp-new"))
	if got := store.buckets["exp-new"]; got != wantBucket {
		t.Fatalf("session_bucket scope 必须使用稳定分桶: got %q want %q", got, wantBucket)
	}
}

func TestResolveSessionRolloutDefaultsWithoutExperimentOrOnError(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC) }
	empty := &rolloutFakeStore{fakeJudgmentStore: &fakeJudgmentStore{}}
	decision := (&Runner{Store: empty, Now: now}).ResolveSessionRollout(
		context.Background(), "org-1", detection.RolloutScope{}, "sess-a")
	if decision.Source != detection.DecisionSourceDefault || decision.Arm != detection.ArmPrimary ||
		decision.ExperimentID != "" {
		t.Fatalf("无活动实验应保持 primary/default: %+v", decision)
	}

	failing := &rolloutFakeStore{fakeJudgmentStore: &fakeJudgmentStore{}, listErr: errors.New("db down")}
	var logs bytes.Buffer
	decision = (&Runner{
		Store: failing, Now: now,
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	}).ResolveSessionRollout(context.Background(), "org-1", detection.RolloutScope{}, "sess-a")
	if decision.Source != detection.DecisionSourceDefault || decision.Arm != detection.ArmPrimary {
		t.Fatalf("存储失败应保持 primary/default: %+v", decision)
	}
	if !bytes.Contains(logs.Bytes(), []byte("保持 primary 行为")) {
		t.Fatalf("存储失败必须显式记录: %s", logs.String())
	}
}
