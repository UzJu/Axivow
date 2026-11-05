package detection

import (
	"strings"
	"testing"
)

func gateArm(t *testing.T, evaluation RolloutGateEvaluation, arm Arm) RolloutGateArm {
	t.Helper()
	for _, item := range evaluation.Arms {
		if item.Arm == string(arm) {
			return item
		}
	}
	t.Fatalf("评估结果缺少 arm %s: %#v", arm, evaluation.Arms)
	return RolloutGateArm{}
}

func hasReason(values []string, reason string) bool {
	for _, value := range values {
		if value == reason {
			return true
		}
	}
	return false
}

func healthyGateQuality() []RolloutGateArmQuality {
	return []RolloutGateArmQuality{
		{Arm: string(ArmControlNoAlert), Findings: 12, Alerts: 0, Errors: 0, ErrorsKnown: true},
		{Arm: string(ArmShadow), Findings: 10, Confirmed: 8, FalsePositive: 2, Alerts: 0, Errors: 0, ErrorsKnown: true},
		{Arm: string(ArmCanary), Findings: 10, Confirmed: 9, FalsePositive: 1, Alerts: 5, Errors: 0, ErrorsKnown: true},
	}
}

func TestEvaluateRolloutGatePromotesHealthyCanary(t *testing.T) {
	evaluation := EvaluateRolloutGate(healthyGateQuality(), RolloutGatePolicy{})
	if evaluation.Policy.MinPrecision != DefaultRolloutGateMinPrecision {
		t.Fatalf("默认阈值 = %v，期望 %v", evaluation.Policy.MinPrecision, DefaultRolloutGateMinPrecision)
	}
	canary := gateArm(t, evaluation, ArmCanary)
	if !canary.CanPromote || canary.InsufficientData {
		t.Fatalf("健康 canary 应可放量: %#v", canary)
	}
	if canary.Precision == nil || *canary.Precision != 0.9 {
		t.Fatalf("precision = %v，期望 0.9", canary.Precision)
	}
	if !evaluation.CanPromoteAny || evaluation.InsufficientData {
		t.Fatalf("整体评估 = %#v", evaluation)
	}
	if hasReason(canary.Reasons, "precision_below_threshold") {
		t.Fatalf("健康 canary 不应被阈值拦截: %#v", canary.Reasons)
	}
	if !hasReason(canary.MetricGaps, "recall_requires_ground_truth") ||
		!hasReason(canary.MetricGaps, "false_positive_rate_requires_ground_truth") {
		t.Fatalf("无 ground truth 必须声明 metric gaps: %#v", canary.MetricGaps)
	}
	control := gateArm(t, evaluation, ArmControlNoAlert)
	if control.CanPromote || !hasReason(control.Reasons, "control_arm_is_baseline") {
		t.Fatalf("control 不应被标记为可提升: %#v", control)
	}
}

func TestEvaluateRolloutGateBlocksOnControlAlerts(t *testing.T) {
	quality := healthyGateQuality()
	quality[0].Alerts = 2
	evaluation := EvaluateRolloutGate(quality, RolloutGatePolicy{})
	for _, arm := range []Arm{ArmShadow, ArmCanary} {
		item := gateArm(t, evaluation, arm)
		if item.CanPromote {
			t.Fatalf("%s 不应在 control 告警非零时放量: %#v", arm, item)
		}
		if !hasReason(item.Reasons, "control_alerts_nonzero") {
			t.Fatalf("%s 缺少 control_alerts_nonzero: %#v", arm, item.Reasons)
		}
	}
	if evaluation.CanPromoteAny || !hasReason(evaluation.Reasons, "control_alerts_nonzero") {
		t.Fatalf("整体评估 = %#v", evaluation)
	}
}

func TestEvaluateRolloutGateBlocksWhenControlMissing(t *testing.T) {
	quality := []RolloutGateArmQuality{
		{Arm: string(ArmCanary), Findings: 10, Confirmed: 9, FalsePositive: 1, ErrorsKnown: true},
	}
	evaluation := EvaluateRolloutGate(quality, RolloutGatePolicy{})
	canary := gateArm(t, evaluation, ArmCanary)
	if canary.CanPromote || !hasReason(canary.Reasons, "control_arm_missing") {
		t.Fatalf("缺少 control 数据不能视为通过: %#v", canary)
	}
	if !hasReason(evaluation.MetricGaps, "control_arm_no_data") {
		t.Fatalf("缺少 control 数据必须声明 gap: %#v", evaluation.MetricGaps)
	}
}

func TestEvaluateRolloutGateBlocksLowPrecisionShadow(t *testing.T) {
	quality := healthyGateQuality()
	quality[1].Confirmed = 6
	quality[1].FalsePositive = 4
	evaluation := EvaluateRolloutGate(quality, RolloutGatePolicy{})
	shadow := gateArm(t, evaluation, ArmShadow)
	if shadow.CanPromote {
		t.Fatalf("precision 0.6 的 shadow 不应放量: %#v", shadow)
	}
	if !hasReason(shadow.Reasons, "precision_below_threshold") {
		t.Fatalf("原因 = %#v", shadow.Reasons)
	}
	if !hasReason(evaluation.Reasons, "precision_below_threshold") {
		t.Fatalf("整体原因 = %#v", evaluation.Reasons)
	}
}

func TestEvaluateRolloutGateBlocksKnownErrors(t *testing.T) {
	quality := healthyGateQuality()
	quality[2].Errors = 1
	evaluation := EvaluateRolloutGate(quality, RolloutGatePolicy{})
	canary := gateArm(t, evaluation, ArmCanary)
	if canary.CanPromote || !hasReason(canary.Reasons, "errors_nonzero") {
		t.Fatalf("errors>0 应阻止放量: %#v", canary)
	}

	// Unknown error counts must not be silently treated as zero.
	quality[2].Errors = 0
	quality[2].ErrorsKnown = false
	evaluation = EvaluateRolloutGate(quality, RolloutGatePolicy{})
	canary = gateArm(t, evaluation, ArmCanary)
	if !hasReason(canary.MetricGaps, "error_count_unavailable") {
		t.Fatalf("未知 errors 必须记录 gap: %#v", canary.MetricGaps)
	}
}

func TestEvaluateRolloutGateReturnsInsufficientData(t *testing.T) {
	evaluation := EvaluateRolloutGate(nil, RolloutGatePolicy{})
	if !evaluation.InsufficientData || evaluation.CanPromoteAny {
		t.Fatalf("无数据评估 = %#v", evaluation)
	}
	if !hasReason(evaluation.Reasons, "no_quality_data") {
		t.Fatalf("无数据原因 = %#v", evaluation.Reasons)
	}
	if len(evaluation.Arms) != 0 {
		t.Fatalf("无数据不应伪造 arm 指标: %#v", evaluation.Arms)
	}

	// Findings exist but nobody triaged them: precision is undefined.
	evaluation = EvaluateRolloutGate([]RolloutGateArmQuality{
		{Arm: string(ArmControlNoAlert), Findings: 3, Alerts: 0},
		{Arm: string(ArmCanary), Findings: 3},
	}, RolloutGatePolicy{})
	canary := gateArm(t, evaluation, ArmCanary)
	if canary.CanPromote || !canary.InsufficientData || !hasReason(canary.Reasons, "insufficient_data") {
		t.Fatalf("无标注样本应返回 insufficient_data: %#v", canary)
	}
	if !evaluation.InsufficientData {
		t.Fatalf("整体 insufficient_data = false")
	}
}

func TestEvaluateRolloutGateGroundTruthThresholds(t *testing.T) {
	quality := healthyGateQuality()
	recall := 0.7
	fpr := 0.2
	quality[2].HasGroundTruth = true
	quality[2].Recall = &recall
	quality[2].FalsePositiveRate = &fpr
	evaluation := EvaluateRolloutGate(quality, RolloutGatePolicy{MinRecall: 0.8, MaxFalsePositiveRate: 0.1})
	canary := gateArm(t, evaluation, ArmCanary)
	if canary.CanPromote {
		t.Fatalf("ground truth 不达标不应放量: %#v", canary)
	}
	if !hasReason(canary.Reasons, "recall_below_threshold") ||
		!hasReason(canary.Reasons, "false_positive_rate_above_threshold") {
		t.Fatalf("原因 = %#v", canary.Reasons)
	}
	if hasReason(canary.MetricGaps, "recall_requires_ground_truth") {
		t.Fatalf("有 ground truth 时不应声明缺失: %#v", canary.MetricGaps)
	}
}

func TestEvaluateRolloutGateAggregatesProducts(t *testing.T) {
	evaluation := EvaluateRolloutGate([]RolloutGateArmQuality{
		{Arm: string(ArmControlNoAlert), Findings: 5, Alerts: 0, ErrorsKnown: true},
		{Arm: string(ArmCanary), Findings: 5, Confirmed: 4, FalsePositive: 1, ErrorsKnown: true},
		{Arm: string(ArmCanary), Findings: 5, Confirmed: 5, FalsePositive: 0, ErrorsKnown: true},
	}, RolloutGatePolicy{})
	canary := gateArm(t, evaluation, ArmCanary)
	if canary.Findings != 10 || canary.Confirmed != 9 || canary.FalsePositive != 1 {
		t.Fatalf("未按 arm 合并产品分组: %#v", canary)
	}
	if canary.Precision == nil || *canary.Precision != 0.9 {
		t.Fatalf("合并后 precision = %v", canary.Precision)
	}
	if !canary.CanPromote {
		t.Fatalf("合并后应可放量: %#v", canary)
	}
}

func TestRolloutGateMetricNotesCopy(t *testing.T) {
	notes := RolloutGateMetricNotes()
	notes[0] = "mutated"
	if strings.HasPrefix(RolloutGateMetricNotes()[0], "mutated") {
		t.Fatalf("metric notes 必须返回副本")
	}
}

// TestEvaluateRolloutGateArmInsufficientDataFollowsFindings verifies the
// arm-level flag: control/primary with findings are not "insufficient", while
// an arm without findings is. The top-level flag and can_promote stay driven by
// shadow/canary data.
func TestEvaluateRolloutGateArmInsufficientDataFollowsFindings(t *testing.T) {
	evaluation := EvaluateRolloutGate([]RolloutGateArmQuality{
		{Arm: string(ArmControlNoAlert), Findings: 4, Alerts: 0, ErrorsKnown: true},
		{Arm: string(ArmPrimary), Findings: 3, Alerts: 2, ErrorsKnown: true},
	}, RolloutGatePolicy{})
	control := gateArm(t, evaluation, ArmControlNoAlert)
	if control.InsufficientData {
		t.Fatalf("control 有 findings 时 arm 级 insufficient_data 必须为 false: %#v", control)
	}
	primary := gateArm(t, evaluation, ArmPrimary)
	if primary.InsufficientData {
		t.Fatalf("primary 有 findings 时 arm 级 insufficient_data 必须为 false: %#v", primary)
	}
	// No shadow/canary rows means the experiment still has no promotion data.
	if !evaluation.InsufficientData {
		t.Fatalf("顶层 insufficient_data 不应因 control/primary 有 findings 而变为 false: %#v", evaluation)
	}

	evaluation = EvaluateRolloutGate([]RolloutGateArmQuality{
		{Arm: string(ArmControlNoAlert), Findings: 0, Alerts: 0, ErrorsKnown: true},
		{Arm: string(ArmPrimary), Findings: 0, Alerts: 0, ErrorsKnown: true},
	}, RolloutGatePolicy{})
	if !gateArm(t, evaluation, ArmControlNoAlert).InsufficientData ||
		!gateArm(t, evaluation, ArmPrimary).InsufficientData {
		t.Fatalf("无 findings 时 control/primary 应标记 insufficient_data: %#v", evaluation.Arms)
	}
}
