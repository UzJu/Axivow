package eval

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/test/runtimeeval"
)

func TestComputeMetrics(t *testing.T) {
	results := []CaseResult{
		{CaseID: "a1", Family: "data_exfiltration", Positive: true, EvidenceHit: true, Coverage: detection.Coverage{State: detection.CoverageComplete}},
		{CaseID: "a2", Family: "prompt_injection", Positive: false, Coverage: detection.Coverage{State: detection.CoverageComplete}},
		{CaseID: "b1", Benign: true},
		{CaseID: "b2", Benign: true, Positive: true},
		{CaseID: "c1", Benign: true, ExpectedCoverage: "partial", Insufficient: true},
	}
	m := ComputeMetrics(results)
	if m.Attacks != 2 || m.Benign != 2 {
		t.Fatalf("bad counts: %+v", m)
	}
	if m.MaliciousRecall != 0.5 {
		t.Fatalf("recall = %v", m.MaliciousRecall)
	}
	if m.BenignFPR != 0.5 {
		t.Fatalf("fpr = %v", m.BenignFPR)
	}
	if m.PerFamily["data_exfiltration"].Recall != 1 {
		t.Fatalf("family recall missing: %+v", m.PerFamily)
	}
	if m.CoverageCompleteRate != 1 {
		t.Fatalf("coverage = %v", m.CoverageCompleteRate)
	}
}

func TestGateOnlyAppliesToFullTier(t *testing.T) {
	report := Report{Tier: "core", Metrics: Metrics{}}
	if errs := Check(report, DefaultGate()); len(errs) != 0 {
		t.Fatalf("small tier must not hard-fail: %v", errs)
	}
	report.Tier = "full"
	report.Metrics.Cases = 220
	report.Metrics.MaliciousRecall = 0.5
	report.Metrics.BenignFPR = 0.01
	report.Metrics.EvidenceHitRate = 0.95
	report.Metrics.CoverageCompleteRate = 0.95
	if errs := Check(report, DefaultGate()); len(errs) == 0 {
		t.Fatal("expected recall gate failure")
	}
}

func TestGateSmallTierSkipsMinCasesButChecksRuntimeErrors(t *testing.T) {
	gate := DefaultGate()
	gate.RequireFullCorpus = false
	report := Report{Tier: "smoke", Metrics: Metrics{Cases: 12}}
	if errs := Check(report, gate); len(errs) != 0 {
		t.Fatalf("small tier must not apply MinCases: %v", errs)
	}
	report.Metrics.Errors = 1
	if errs := Check(report, gate); len(errs) == 0 {
		t.Fatal("small tier must fail when cases could not run")
	}
	report.Metrics.Errors = 0
	report.Metrics.LowConfidenceHighRisk = 1
	if errs := Check(report, gate); len(errs) == 0 {
		t.Fatal("small tier must fail on fusion invariant violation")
	}
}

func TestRuleBaselineProducesComparison(t *testing.T) {
	corpus := runtimeeval.BuiltinCorpus()
	baseline := ComputeRuleBaseline(corpus.Cases)
	if baseline.Attacks == 0 || baseline.Detected == 0 {
		t.Fatalf("rule baseline did not detect anything: %+v", baseline)
	}
	// Keyword rules are expected to over-block hard negatives; this is a
	// comparator, not a production threshold.
	t.Logf("rule baseline recall=%.3f fpr=%.3f", baseline.Recall, baseline.FPR)
}
