package detection

import (
	"sort"
	"strings"
	"time"
)

// DefaultRolloutGateMinPrecision is the default precision threshold for
// promoting shadow/canary results. Precision is triage-based:
// confirmed / (confirmed + false_positive). A missing denominator is
// insufficient data, never a pass.
const DefaultRolloutGateMinPrecision = 0.80

// RolloutGatePolicy configures promotion thresholds. Zero values fall back to
// defaults (MinPrecision) or disable the optional ground-truth checks
// (MinRecall/MaxFalsePositiveRate) because runtime findings do not carry
// labeled ground truth.
type RolloutGatePolicy struct {
	MinPrecision         float64 `json:"min_precision"`
	MinRecall            float64 `json:"min_recall,omitempty"`
	MaxFalsePositiveRate float64 `json:"max_false_positive_rate,omitempty"`
}

// RolloutGateThresholds is echoed per arm so a client can show why an arm was
// blocked without re-deriving defaults.
type RolloutGateThresholds struct {
	MinPrecision         float64 `json:"min_precision"`
	MaxControlAlerts     int64   `json:"max_control_alerts"`
	MaxErrors            int     `json:"max_errors"`
	MinRecall            float64 `json:"min_recall,omitempty"`
	MaxFalsePositiveRate float64 `json:"max_false_positive_rate,omitempty"`
}

// RolloutGateArmQuality is one arm's aggregated quality for the gate. Errors
// must be explicit: an unknown error count is reported as a metric gap and is
// never treated as zero.
type RolloutGateArmQuality struct {
	Arm               string
	Findings          int
	Confirmed         int
	FalsePositive     int
	Alerts            int64
	Errors            int
	ErrorsKnown       bool
	HasGroundTruth    bool
	Recall            *float64
	FalsePositiveRate *float64
}

// RolloutGateArm is the gate decision for one arm.
type RolloutGateArm struct {
	Arm               string                `json:"arm"`
	CanPromote        bool                  `json:"can_promote"`
	Reasons           []string              `json:"reasons"`
	MetricGaps        []string              `json:"metric_gaps"`
	Precision         *float64              `json:"precision"`
	Recall            *float64              `json:"recall"`
	FalsePositiveRate *float64              `json:"false_positive_rate"`
	Findings          int                   `json:"findings"`
	Confirmed         int                   `json:"confirmed"`
	FalsePositive     int                   `json:"false_positive"`
	Alerts            int64                 `json:"alerts"`
	Errors            int                   `json:"errors"`
	ErrorsKnown       bool                  `json:"errors_known"`
	InsufficientData  bool                  `json:"insufficient_data"`
	Thresholds        RolloutGateThresholds `json:"thresholds"`
}

// RolloutGateEvaluation is the pure gate result for an experiment.
type RolloutGateEvaluation struct {
	Policy           RolloutGatePolicy `json:"policy"`
	Arms             []RolloutGateArm  `json:"arms"`
	CanPromoteAny    bool              `json:"can_promote_any"`
	InsufficientData bool              `json:"insufficient_data"`
	Reasons          []string          `json:"reasons"`
	MetricGaps       []string          `json:"metric_gaps"`
}

// RolloutGateReport is the HTTP response for one experiment. It adds request
// context (window/generation time) to the pure evaluation without modifying
// the rollout configuration.
type RolloutGateReport struct {
	ExperimentID     string            `json:"experiment_id"`
	GeneratedAt      time.Time         `json:"generated_at"`
	Since            time.Time         `json:"since"`
	Days             int               `json:"days"`
	Policy           RolloutGatePolicy `json:"policy"`
	Arms             []RolloutGateArm  `json:"arms"`
	CanPromoteAny    bool              `json:"can_promote_any"`
	InsufficientData bool              `json:"insufficient_data"`
	Reasons          []string          `json:"reasons"`
	MetricGaps       []string          `json:"metric_gaps"`
	MetricNotes      []string          `json:"metric_notes"`
}

var rolloutGateNotes = []string{
	"control_no_alert 的告警数必须为 0，否则实验被判定为污染，任何 arm 都不能继续放量",
	"shadow/canary 需要 precision = confirmed / (confirmed + false_positive) >= min_precision",
	"errors 必须显式已知且为 0；未知错误数只记录为 metric_gap，不当作 0",
	"没有可用的已标注样本时返回 insufficient_data，不能视为通过",
	"recall 与 false_positive_rate 只有在存在 ground truth 时才参与判定",
}

// RolloutGateMetricNotes returns a copy of the metric definitions shown next to
// the gate response.
func RolloutGateMetricNotes() []string {
	return append([]string(nil), rolloutGateNotes...)
}

// EvaluateRolloutGate is a pure function: it never reads or writes storage and
// never changes a rollout. It answers "can this arm continue to scale?".
//
// Rules:
//   - control_no_alert alerts must be 0. If the control arm is missing or has
//     alerts, no shadow/canary arm can promote.
//   - shadow/canary need triage-based precision at or above MinPrecision and a
//     known error count of 0.
//   - primary is already at full rollout and is not promotable.
//   - Empty/no triage data yields can_promote=false and insufficient_data=true.
func EvaluateRolloutGate(quality []RolloutGateArmQuality, policy RolloutGatePolicy) RolloutGateEvaluation {
	policy = normalizeRolloutGatePolicy(policy)
	thresholds := RolloutGateThresholds{
		MinPrecision:         policy.MinPrecision,
		MaxControlAlerts:     0,
		MaxErrors:            0,
		MinRecall:            policy.MinRecall,
		MaxFalsePositiveRate: policy.MaxFalsePositiveRate,
	}
	aggregated := aggregateRolloutGateQuality(quality)

	evaluation := RolloutGateEvaluation{
		Policy:     policy,
		Arms:       []RolloutGateArm{},
		Reasons:    []string{},
		MetricGaps: []string{},
	}

	control, controlPresent := aggregated[ArmControlNoAlert]
	controlOK := controlPresent && control.Alerts == 0
	if !controlPresent {
		evaluation.Reasons = gateAppendUnique(evaluation.Reasons, "control_arm_missing")
		evaluation.MetricGaps = gateAppendUnique(evaluation.MetricGaps, "control_arm_no_data")
	}
	if controlPresent && control.Alerts > 0 {
		evaluation.Reasons = gateAppendUnique(evaluation.Reasons, "control_alerts_nonzero")
	}

	shadowCanaryTotal := 0
	shadowCanaryInsufficient := 0
	for _, arm := range []Arm{ArmControlNoAlert, ArmShadow, ArmCanary, ArmPrimary} {
		item, ok := aggregated[arm]
		if !ok {
			continue
		}
		result := rolloutGateArm(arm, item, thresholds, evaluation.Policy)
		if arm == ArmShadow || arm == ArmCanary {
			shadowCanaryTotal++
			if result.InsufficientData {
				shadowCanaryInsufficient++
			}
			if !controlOK {
				reason := "control_arm_missing"
				if controlPresent {
					reason = "control_alerts_nonzero"
				}
				if !gateContainsString(result.Reasons, reason) {
					result.Reasons = append(result.Reasons, reason)
				}
				result.CanPromote = false
			}
		}
		evaluation.Arms = append(evaluation.Arms, result)
		for _, reason := range result.Reasons {
			evaluation.Reasons = gateAppendUnique(evaluation.Reasons, reason)
		}
		for _, gap := range result.MetricGaps {
			evaluation.MetricGaps = gateAppendUnique(evaluation.MetricGaps, gap)
		}
		if result.CanPromote {
			evaluation.CanPromoteAny = true
		}
	}

	// Unknown arms are reported but never promotable.
	var unknown []string
	for arm := range aggregated {
		if arm == ArmControlNoAlert || arm == ArmShadow || arm == ArmCanary || arm == ArmPrimary {
			continue
		}
		unknown = append(unknown, string(arm))
	}
	sort.Strings(unknown)
	for _, name := range unknown {
		item := aggregated[Arm(name)]
		evaluation.Arms = append(evaluation.Arms, RolloutGateArm{
			Arm:              name,
			CanPromote:       false,
			Reasons:          []string{"unknown_arm"},
			MetricGaps:       []string{"unknown_arm"},
			Precision:        precisionOf(item),
			Findings:         item.Findings,
			Confirmed:        item.Confirmed,
			FalsePositive:    item.FalsePositive,
			Alerts:           item.Alerts,
			Errors:           item.Errors,
			ErrorsKnown:      item.ErrorsKnown,
			InsufficientData: true,
			Thresholds:       thresholds,
		})
		evaluation.MetricGaps = gateAppendUnique(evaluation.MetricGaps, "unknown_arm")
	}

	switch {
	case shadowCanaryTotal == 0:
		evaluation.InsufficientData = true
		evaluation.Reasons = gateAppendUnique(evaluation.Reasons, "no_quality_data")
		evaluation.MetricGaps = gateAppendUnique(evaluation.MetricGaps, "no_quality_data")
	case shadowCanaryInsufficient == shadowCanaryTotal:
		evaluation.InsufficientData = true
	}
	return evaluation
}

func normalizeRolloutGatePolicy(policy RolloutGatePolicy) RolloutGatePolicy {
	if policy.MinPrecision <= 0 {
		policy.MinPrecision = DefaultRolloutGateMinPrecision
	}
	if policy.MinPrecision > 1 {
		policy.MinPrecision = 1
	}
	if policy.MinRecall < 0 {
		policy.MinRecall = 0
	}
	if policy.MinRecall > 1 {
		policy.MinRecall = 1
	}
	if policy.MaxFalsePositiveRate < 0 {
		policy.MaxFalsePositiveRate = 0
	}
	if policy.MaxFalsePositiveRate > 1 {
		policy.MaxFalsePositiveRate = 1
	}
	return policy
}

// aggregateRolloutGateQuality merges rows for the same arm (for example across
// agent products) by summing counts. Ground-truth metrics are taken from the
// row that provides them; they are not averaged, because a weighted merge of
// rates without sample counts would be misleading.
func aggregateRolloutGateQuality(quality []RolloutGateArmQuality) map[Arm]RolloutGateArmQuality {
	out := map[Arm]RolloutGateArmQuality{}
	for _, row := range quality {
		arm := Arm(strings.TrimSpace(row.Arm))
		if arm == "" {
			continue
		}
		current, ok := out[arm]
		if !ok {
			current = row
			current.Arm = string(arm)
			out[arm] = current
			continue
		}
		current.Findings += row.Findings
		current.Confirmed += row.Confirmed
		current.FalsePositive += row.FalsePositive
		current.Alerts += row.Alerts
		current.Errors += row.Errors
		current.ErrorsKnown = current.ErrorsKnown || row.ErrorsKnown
		current.HasGroundTruth = current.HasGroundTruth || row.HasGroundTruth
		if row.HasGroundTruth && row.Recall != nil {
			current.Recall = row.Recall
		}
		if row.HasGroundTruth && row.FalsePositiveRate != nil {
			current.FalsePositiveRate = row.FalsePositiveRate
		}
		out[arm] = current
	}
	return out
}

func rolloutGateArm(arm Arm, quality RolloutGateArmQuality, thresholds RolloutGateThresholds,
	policy RolloutGatePolicy) RolloutGateArm {
	result := RolloutGateArm{
		Arm:              string(arm),
		Reasons:          []string{},
		MetricGaps:       []string{},
		Precision:        precisionOf(quality),
		Findings:         quality.Findings,
		Confirmed:        quality.Confirmed,
		FalsePositive:    quality.FalsePositive,
		Alerts:           quality.Alerts,
		Errors:           quality.Errors,
		ErrorsKnown:      quality.ErrorsKnown,
		InsufficientData: true,
		Thresholds:       thresholds,
	}
	if !quality.HasGroundTruth {
		result.MetricGaps = append(result.MetricGaps,
			"recall_requires_ground_truth", "false_positive_rate_requires_ground_truth")
	} else {
		result.Recall = quality.Recall
		result.FalsePositiveRate = quality.FalsePositiveRate
	}
	if !quality.ErrorsKnown {
		result.MetricGaps = gateAppendUnique(result.MetricGaps, "error_count_unavailable")
	}

	switch arm {
	case ArmControlNoAlert:
		result.CanPromote = false
		// The arm-level flag describes whether this arm has observed findings.
		// Control is never promotable, but reporting insufficient_data=true when
		// findings exist misleads the console.
		result.InsufficientData = quality.Findings == 0
		result.Reasons = append(result.Reasons, "control_arm_is_baseline")
		if quality.Alerts > 0 {
			result.Reasons = gateAppendUnique(result.Reasons, "control_alerts_nonzero")
		}
		return result
	case ArmPrimary:
		result.CanPromote = false
		result.InsufficientData = quality.Findings == 0
		result.Reasons = append(result.Reasons, "already_primary")
		return result
	case ArmShadow, ArmCanary:
		// handled below
	default:
		result.CanPromote = false
		result.Reasons = append(result.Reasons, "unknown_arm")
		return result
	}

	if quality.Findings == 0 && quality.Confirmed == 0 && quality.FalsePositive == 0 {
		result.Reasons = append(result.Reasons, "insufficient_data")
		return result
	}
	if result.Precision == nil {
		result.Reasons = append(result.Reasons, "insufficient_data")
		return result
	}
	result.InsufficientData = false
	if *result.Precision < policy.MinPrecision {
		result.Reasons = append(result.Reasons, "precision_below_threshold")
	}
	if quality.ErrorsKnown && quality.Errors > thresholds.MaxErrors {
		result.Reasons = append(result.Reasons, "errors_nonzero")
	}
	if quality.HasGroundTruth {
		if policy.MinRecall > 0 && result.Recall != nil && *result.Recall < policy.MinRecall {
			result.Reasons = append(result.Reasons, "recall_below_threshold")
		}
		if policy.MaxFalsePositiveRate > 0 && result.FalsePositiveRate != nil &&
			*result.FalsePositiveRate > policy.MaxFalsePositiveRate {
			result.Reasons = append(result.Reasons, "false_positive_rate_above_threshold")
		}
	}
	result.CanPromote = len(result.Reasons) == 0
	return result
}

func precisionOf(quality RolloutGateArmQuality) *float64 {
	denominator := quality.Confirmed + quality.FalsePositive
	if denominator <= 0 {
		return nil
	}
	value := float64(quality.Confirmed) / float64(denominator)
	return &value
}

func gateAppendUnique(values []string, value string) []string {
	if gateContainsString(values, value) {
		return values
	}
	return append(values, value)
}

func gateContainsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
