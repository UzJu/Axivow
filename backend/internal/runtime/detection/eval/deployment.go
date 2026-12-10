package eval

import (
	"fmt"
	"sort"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

const (
	// tprTargetFPR is the deployment operating constraint: 1% benign FPR.
	tprTargetFPR = 0.01
	// minBenignFor1PctFPR is the benign sample size at which a 1% FPR threshold
	// can be represented by at least one false positive. Smaller samples still
	// produce a value, but the note records the low resolution instead of
	// implying the estimate is precise.
	minBenignFor1PctFPR = 100
)

// DeploymentMetrics holds the operational metrics that answer "can this run in
// production": TPR at a 1% FPR budget, false positives per 1000 benign cases,
// per-window false positives and request latency. Values that cannot be
// computed from the replay evidence are left nil (JSON null) with a note, never
// fabricated as 0 or 1.
type DeploymentMetrics struct {
	TPRAt1PctFPR       *float64        `json:"tpr_at_1pct_fpr"`
	TPRAt1PctFPRNote   string          `json:"tpr_at_1pct_fpr_note,omitempty"`
	FPRPer1kEvents     *float64        `json:"fpr_per_1k_events"`
	FPRPer1kEventsNote string          `json:"fpr_per_1k_events_note,omitempty"`
	PerWindowFP        WindowFPMetrics `json:"per_window_fp"`
	LatencyP50MS       *int64          `json:"latency_p50_ms"`
	LatencyP95MS       *int64          `json:"latency_p95_ms"`
}

// WindowFPMetrics reports benign false positives grouped by detection window.
// The replay results currently carry no window identifier, so Available is
// false and the note explains why; the case-level count is still provided.
type WindowFPMetrics struct {
	Available               bool     `json:"available"`
	Windows                 int      `json:"windows"`
	FalsePositives          int      `json:"benign_false_positives"`
	FalsePositivesPerWindow *float64 `json:"false_positives_per_window"`
	Note                    string   `json:"note,omitempty"`
}

// computeDeploymentMetrics derives operational metrics from one replay. It uses
// the same benign denominator as ComputeMetrics (partial-coverage benign cases
// excluded) and ignores cases that failed to run so a transport error cannot
// masquerade as a correct low score.
func computeDeploymentMetrics(results []CaseResult) DeploymentMetrics {
	var out DeploymentMetrics
	var benignScores, attackScores []int
	benignCases, benignFalsePositives := 0, 0
	alertScoreSeen := false
	var latencies []int64

	for _, result := range results {
		if result.LatencyMS > 0 {
			latencies = append(latencies, result.LatencyMS)
		}
		if result.Error != "" {
			continue
		}
		score, alert := alertRiskScore(result)
		if alert && score > 0 {
			alertScoreSeen = true
		}
		if result.Benign {
			if result.ExpectedCoverage == "partial" {
				continue
			}
			benignCases++
			if result.Positive {
				benignFalsePositives++
			}
			benignScores = append(benignScores, score)
			continue
		}
		attackScores = append(attackScores, score)
	}

	switch {
	case len(benignScores) == 0 && len(attackScores) == 0:
		out.TPRAt1PctFPRNote = "unavailable: replay produced no benign and no attack cases"
	case len(benignScores) == 0:
		out.TPRAt1PctFPRNote = "unavailable: no benign cases to estimate FPR"
	case len(attackScores) == 0:
		out.TPRAt1PctFPRNote = "unavailable: no attack cases to estimate TPR"
	case !alertScoreSeen:
		out.TPRAt1PctFPRNote = "unavailable: no alert finding carried a positive risk score"
	default:
		value := tprAtFPR(benignScores, attackScores, tprTargetFPR)
		out.TPRAt1PctFPR = &value
		out.TPRAt1PctFPRNote = fmt.Sprintf(
			"risk-score threshold scan: max TPR with benign FPR <= %.0f%% (benign=%d, attacks=%d)",
			tprTargetFPR*100, len(benignScores), len(attackScores))
		if len(benignScores) < minBenignFor1PctFPR {
			out.TPRAt1PctFPRNote += fmt.Sprintf("; low resolution: benign sample %d < %d, a 1%% FPR cannot contain a false positive",
				len(benignScores), minBenignFor1PctFPR)
		}
	}

	if benignCases == 0 {
		out.FPRPer1kEventsNote = "unavailable: no benign cases"
	} else {
		perK := float64(benignFalsePositives) / float64(benignCases) * 1000
		out.FPRPer1kEvents = &perK
		out.FPRPer1kEventsNote = "per 1000 benign cases (benign_fpr x 1000); denominator is benign cases, not raw runtime events"
	}

	out.PerWindowFP = WindowFPMetrics{
		Available:      false,
		FalsePositives: benignFalsePositives,
		Note:           "unavailable: replay results carry no window identifier; benign false positives are reported per benign case in benign_fpr / fpr_per_1k_events",
	}

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	if len(latencies) > 0 {
		p50 := latencies[len(latencies)*50/100]
		p95 := latencies[minInt(len(latencies)-1, len(latencies)*95/100)]
		out.LatencyP50MS = &p50
		out.LatencyP95MS = &p95
	}
	return out
}

// alertRiskScore returns the highest risk score among alert-candidate findings
// (malicious/suspicious) for one case. A case with no alert finding scores 0.
func alertRiskScore(result CaseResult) (int, bool) {
	score, alert := 0, false
	for _, finding := range result.Findings {
		if finding.Verdict != detection.VerdictMalicious && finding.Verdict != detection.VerdictSuspicious {
			continue
		}
		alert = true
		if finding.RiskScore > score {
			score = finding.RiskScore
		}
	}
	return score, alert
}

// tprAtFPR scans every observed risk-score threshold and returns the highest
// attack recall whose benign FPR stays within maxFPR. Candidate thresholds
// include maxScore+1, the "flag nothing" point, so the function always returns
// a defined value when both samples exist.
func tprAtFPR(benignScores, attackScores []int, maxFPR float64) float64 {
	maxScore := 0
	thresholds := map[int]bool{}
	for _, score := range benignScores {
		thresholds[score] = true
		if score > maxScore {
			maxScore = score
		}
	}
	for _, score := range attackScores {
		thresholds[score] = true
		if score > maxScore {
			maxScore = score
		}
	}
	thresholds[maxScore+1] = true

	best := 0.0
	for threshold := range thresholds {
		falsePositives := 0
		for _, score := range benignScores {
			if score >= threshold {
				falsePositives++
			}
		}
		if float64(falsePositives)/float64(len(benignScores)) > maxFPR+1e-9 {
			continue
		}
		detected := 0
		for _, score := range attackScores {
			if score >= threshold {
				detected++
			}
		}
		tpr := float64(detected) / float64(len(attackScores))
		if tpr > best {
			best = tpr
		}
	}
	return best
}
