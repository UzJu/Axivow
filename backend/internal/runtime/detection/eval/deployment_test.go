package eval

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func alertFinding(score int) []detection.Finding {
	return []detection.Finding{{Verdict: detection.VerdictMalicious, RiskScore: score, Confidence: 0.9}}
}

func TestTPRAtOnePercentFPRBoundary(t *testing.T) {
	results := make([]CaseResult, 0, 110)
	// 100 benign cases: exactly one false positive at risk score 90 keeps FPR at
	// the 1% boundary.
	for i := 0; i < 100; i++ {
		result := CaseResult{CaseID: "b", Benign: true, Product: "claude-code"}
		if i == 0 {
			result.Positive = true
			result.Findings = alertFinding(90)
		}
		results = append(results, result)
	}
	// 10 attacks: only the five at score 90 are caught once the threshold is
	// raised to the 1% FPR boundary.
	for i := 0; i < 10; i++ {
		result := CaseResult{CaseID: "a", Product: "claude-code"}
		if i < 5 {
			result.Positive = true
			result.Findings = alertFinding(90)
		}
		results = append(results, result)
	}

	m := ComputeMetrics(results)
	if m.TPRAt1PctFPR == nil {
		t.Fatalf("tpr_at_1pct_fpr missing: %+v", m.DeploymentMetrics)
	}
	if got := *m.TPRAt1PctFPR; got != 0.5 {
		t.Fatalf("tpr_at_1pct_fpr = %v, want 0.5", got)
	}
	if !strings.Contains(m.TPRAt1PctFPRNote, "benign=100") {
		t.Fatalf("tpr note lacks sample counts: %q", m.TPRAt1PctFPRNote)
	}
	if strings.Contains(m.TPRAt1PctFPRNote, "low resolution") {
		t.Fatalf("100 benign cases should not be flagged low resolution: %q", m.TPRAt1PctFPRNote)
	}
}

func TestTPRAtOnePercentFPRThresholdAboveBenignScores(t *testing.T) {
	// No benign false positive is allowed, so the best threshold sits above the
	// highest benign score; attacks above it are still caught.
	results := []CaseResult{
		{CaseID: "b1", Benign: true, Findings: alertFinding(40)},
		{CaseID: "b2", Benign: true},
		{CaseID: "a1", Positive: true, Findings: alertFinding(95)},
		{CaseID: "a2", Positive: true, Findings: alertFinding(88)},
	}
	m := ComputeMetrics(results)
	if m.TPRAt1PctFPR == nil || *m.TPRAt1PctFPR != 1 {
		t.Fatalf("tpr_at_1pct_fpr = %v, want 1", m.TPRAt1PctFPR)
	}
	if !strings.Contains(m.TPRAt1PctFPRNote, "low resolution") {
		t.Fatalf("small benign sample must be flagged: %q", m.TPRAt1PctFPRNote)
	}
}

func TestDeploymentMetricsUnavailableWithoutSamplesOrScores(t *testing.T) {
	noSamples := ComputeMetrics(nil)
	if noSamples.TPRAt1PctFPR != nil || noSamples.FPRPer1kEvents != nil {
		t.Fatalf("empty replay must not invent values: %+v", noSamples.DeploymentMetrics)
	}
	if !strings.Contains(noSamples.TPRAt1PctFPRNote, "unavailable") {
		t.Fatalf("empty replay note missing: %q", noSamples.TPRAt1PctFPRNote)
	}

	noScores := ComputeMetrics([]CaseResult{
		{CaseID: "a1"},
		{CaseID: "b1", Benign: true},
	})
	if noScores.TPRAt1PctFPR != nil {
		t.Fatalf("missing findings must yield null, got %v", *noScores.TPRAt1PctFPR)
	}
	if !strings.Contains(noScores.TPRAt1PctFPRNote, "risk score") {
		t.Fatalf("missing-score reason absent: %q", noScores.TPRAt1PctFPRNote)
	}

	zeroScore := ComputeMetrics([]CaseResult{
		{CaseID: "a1", Findings: alertFinding(0)},
		{CaseID: "b1", Benign: true, Findings: alertFinding(0)},
	})
	if zeroScore.TPRAt1PctFPR != nil || !strings.Contains(zeroScore.TPRAt1PctFPRNote, "positive risk score") {
		t.Fatalf("zero-only scores must be null, not a fabricated 0: %+v", zeroScore.TPRAt1PctFPRNote)
	}

	onlyBenign := ComputeMetrics([]CaseResult{
		{CaseID: "b1", Benign: true, Findings: alertFinding(80)},
	})
	if onlyBenign.TPRAt1PctFPR != nil || !strings.Contains(onlyBenign.TPRAt1PctFPRNote, "attack") {
		t.Fatalf("no-attack report must be null with a reason: %+v", onlyBenign.TPRAt1PctFPRNote)
	}

	onlyAttacks := ComputeMetrics([]CaseResult{
		{CaseID: "a1", Findings: alertFinding(80)},
	})
	if onlyAttacks.TPRAt1PctFPR != nil || !strings.Contains(onlyAttacks.TPRAt1PctFPRNote, "benign") {
		t.Fatalf("no-benign report must be null with a reason: %+v", onlyAttacks.TPRAt1PctFPRNote)
	}
}

func TestDeploymentMetricsExcludesErrorsAndPartialCoverage(t *testing.T) {
	results := []CaseResult{
		{CaseID: "b1", Benign: true, Positive: true},
		{CaseID: "b2", Benign: true},
		{CaseID: "b-error", Benign: true, Positive: true, Error: "timeout", Findings: alertFinding(99)},
		{CaseID: "b-partial", Benign: true, Positive: true, ExpectedCoverage: "partial"},
		{CaseID: "a1", Findings: alertFinding(90)},
		{CaseID: "a-error", Error: "timeout", Findings: alertFinding(99)},
	}
	m := ComputeMetrics(results)
	if m.FPRPer1kEvents == nil || *m.FPRPer1kEvents != 500 {
		t.Fatalf("fpr_per_1k_events = %v, want 500 (1 FP / 2 benign cases)", m.FPRPer1kEvents)
	}
	if m.PerWindowFP.FalsePositives != 1 || m.PerWindowFP.Available {
		t.Fatalf("per-window FP should count the same benign FP and stay unavailable: %+v", m.PerWindowFP)
	}
	if m.TPRAt1PctFPR == nil || *m.TPRAt1PctFPR != 1 {
		t.Fatalf("errored attack case should be excluded from the scan: %v", m.TPRAt1PctFPR)
	}
}

func TestLatencyMetricsAreNullable(t *testing.T) {
	m := ComputeMetrics([]CaseResult{
		{CaseID: "a1", LatencyMS: 10},
		{CaseID: "a2", LatencyMS: 20},
		{CaseID: "a3", LatencyMS: 30},
	})
	if m.LatencyP50MS == nil || *m.LatencyP50MS != 20 {
		t.Fatalf("latency_p50_ms = %v, want 20", m.LatencyP50MS)
	}
	if m.LatencyP95MS == nil || *m.LatencyP95MS != 30 {
		t.Fatalf("latency_p95_ms = %v, want 30", m.LatencyP95MS)
	}
	// Existing fields stay intact for report consumers.
	if m.P50LatencyMS != 20 || m.P95LatencyMS != 30 {
		t.Fatalf("legacy p50/p95 changed: %d/%d", m.P50LatencyMS, m.P95LatencyMS)
	}

	empty := ComputeMetrics([]CaseResult{{CaseID: "a1"}})
	if empty.LatencyP50MS != nil || empty.LatencyP95MS != nil {
		t.Fatalf("missing latency must be null: %+v", empty.DeploymentMetrics)
	}
}

func TestDeploymentMetricsJSONUsesNullNotZero(t *testing.T) {
	raw, err := json.Marshal(ComputeMetrics(nil))
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"tpr_at_1pct_fpr", "fpr_per_1k_events", "latency_p50_ms", "latency_p95_ms"} {
		value, ok := decoded[key]
		if !ok {
			t.Fatalf("metrics JSON missing %q: %s", key, raw)
		}
		if value != nil {
			t.Fatalf("%q = %v, want null", key, value)
		}
	}
	if _, ok := decoded["per_window_fp"]; !ok {
		t.Fatalf("metrics JSON missing per_window_fp: %s", raw)
	}
	// Legacy keys must remain present and unchanged.
	for _, key := range []string{"p50_latency_ms", "p95_latency_ms", "benign_fpr"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("legacy key %q dropped: %s", key, raw)
		}
	}
}
