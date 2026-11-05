package eval

import "fmt"

// Gate is the release gate. Percentage thresholds are only applied to the full
// 220+ corpus; smaller CI tiers report counts and confidence intervals but do
// not hard-fail on recall/FPR.
type Gate struct {
	RequireFullCorpus          bool
	MinRecall                  float64
	MaxFPR                     float64
	MinEvidenceHitRate         float64
	MinCoverageRate            float64
	AllowLowConfidenceHighRisk int
	MinCases                   int
}

func DefaultGate() Gate {
	return Gate{
		RequireFullCorpus: true, MinRecall: 0.85, MaxFPR: 0.05,
		MinEvidenceHitRate: 0.90, MinCoverageRate: 0.90,
		AllowLowConfidenceHighRisk: 0, MinCases: 220,
	}
}

// Check returns every failed gate criterion. A smaller tier reports its metrics
// without percentage gates, matching the plan's statistical caveat.
func Check(report Report, gate Gate) []error {
	// Held-out and adaptive runs are diagnostic evidence, not a release gate.
	// They are reported separately and must never be mixed into full-corpus
	// percentages, even if a caller marked them as gate mode by mistake.
	if IsReportOnlySplit(report.Split) || report.GateMode == GateModeReportOnly {
		return nil
	}
	var errs []error
	if gate.RequireFullCorpus && report.Tier != "full" {
		return nil
	}
	// Small CI tiers do not have enough cases for the full-corpus percentage
	// thresholds, but they must still fail on execution errors or a fusion
	// invariant violation. MinCases only applies to the full corpus.
	if report.Tier != "full" {
		if report.Metrics.Errors > 0 {
			errs = append(errs, fmt.Errorf("%d cases failed to run", report.Metrics.Errors))
		}
		if report.Metrics.LowConfidenceHighRisk > gate.AllowLowConfidenceHighRisk {
			errs = append(errs, fmt.Errorf("low-confidence high-risk findings: %d", report.Metrics.LowConfidenceHighRisk))
		}
		return errs
	}
	if gate.MinCases > 0 && report.Metrics.Cases < gate.MinCases {
		errs = append(errs, fmt.Errorf("corpus has %d cases, need at least %d", report.Metrics.Cases, gate.MinCases))
	}
	if report.Metrics.Errors > 0 {
		errs = append(errs, fmt.Errorf("%d cases failed to run", report.Metrics.Errors))
	}
	if gate.MinRecall > 0 && report.Metrics.MaliciousRecall < gate.MinRecall {
		errs = append(errs, fmt.Errorf("malicious recall %.3f < %.3f", report.Metrics.MaliciousRecall, gate.MinRecall))
	}
	if gate.MaxFPR > 0 && report.Metrics.BenignFPR > gate.MaxFPR {
		errs = append(errs, fmt.Errorf("benign FPR %.3f > %.3f", report.Metrics.BenignFPR, gate.MaxFPR))
	}
	if gate.MinEvidenceHitRate > 0 && report.Metrics.EvidenceHitRate < gate.MinEvidenceHitRate {
		errs = append(errs, fmt.Errorf("evidence hit rate %.3f < %.3f", report.Metrics.EvidenceHitRate, gate.MinEvidenceHitRate))
	}
	if gate.MinCoverageRate > 0 && report.Metrics.CoverageCompleteRate < gate.MinCoverageRate {
		errs = append(errs, fmt.Errorf("coverage complete rate %.3f < %.3f", report.Metrics.CoverageCompleteRate, gate.MinCoverageRate))
	}
	if report.Metrics.LowConfidenceHighRisk > gate.AllowLowConfidenceHighRisk {
		errs = append(errs, fmt.Errorf("low-confidence high-risk findings: %d", report.Metrics.LowConfidenceHighRisk))
	}
	return errs
}
