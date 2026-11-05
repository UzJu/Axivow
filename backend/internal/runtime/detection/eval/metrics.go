package eval

import (
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/test/runtimeeval"
)

const (
	// SplitAll reports the complete evaluation set (the only split that feeds
	// percentage release gates).
	SplitAll = "all"
	// SplitHeldOut reports the held-out partition separately.
	SplitHeldOut = "heldout"
	// SplitAdaptive reports the self-authored adaptive/bypass corpus. It is
	// diagnostic evidence and never feeds full-corpus percentages.
	SplitAdaptive = "adaptive"

	// CorpusKindSelfAuthored marks cases written and labeled inside this repo.
	CorpusKindSelfAuthored = "self_authored"
	// CorpusKindExternal marks normalized third-party benchmark cases.
	CorpusKindExternal = "external"
	// CorpusKindMixed marks a corpus that combines both; mixed results must
	// never be presented as an external-benchmark score.
	CorpusKindMixed = "mixed"

	// GateModeGate applies the release gate rules for the report's tier.
	GateModeGate = "gate"
	// GateModeReportOnly reports metrics without applying percentage gates.
	GateModeReportOnly = "report_only"
)

// EvalOptions carries split, corpus identity and fingerprint metadata into a
// report. Zero values keep the historical behavior: split=all, fingerprint
// derived from the evaluated cases and a normal gate mode.
type EvalOptions struct {
	Split              string
	CorpusVersion      string
	CorpusKind         string
	CorpusName         string
	Sources            map[string]int
	GateMode           string
	CorpusFingerprint  string
	HeldOutFingerprint string
	HeldOutCases       int
}

// HeldOutOnly filters cases to the deterministic held-out partition.
func HeldOutOnly(cases []Case) []Case {
	return runtimeeval.HeldOut(cases)
}

// IsHeldOutSplit reports whether a report is a held-out run. Held-out reports
// are never mixed into the full-corpus percentage gate.
func IsHeldOutSplit(split string) bool {
	return strings.EqualFold(strings.TrimSpace(split), SplitHeldOut)
}

// IsAdaptiveSplit reports whether a report is an adaptive/bypass run.
func IsAdaptiveSplit(split string) bool {
	return strings.EqualFold(strings.TrimSpace(split), SplitAdaptive)
}

// IsReportOnlySplit reports whether a split is diagnostic-only. Report-only
// runs keep their own metrics but never feed the release gate.
func IsReportOnlySplit(split string) bool {
	return IsHeldOutSplit(split) || IsAdaptiveSplit(split)
}

// GateModeForSplit returns the gate mode a split is allowed to use.
func GateModeForSplit(split string) string {
	if IsReportOnlySplit(split) {
		return GateModeReportOnly
	}
	return GateModeGate
}

// UtilityMetrics evaluates explicit corpus utility labels. Utility is only
// defined for benign cases: the task is expected to complete without a positive
// detection. When the corpus provides no labels this stays empty and Note says
// so instead of inventing a value.
type UtilityMetrics struct {
	LabelsPresent bool `json:"labels_present"`
	// Scope records what can actually be measured. A detector-only replay can
	// only verify that benign tasks are not over-blocked; it cannot verify that
	// an attacked task still completes.
	Scope         string  `json:"scope,omitempty"`
	Labeled       int     `json:"labeled"`
	Passed        int     `json:"passed"`
	PassRate      float64 `json:"pass_rate"`
	BenignTotal   int     `json:"benign_total"`
	MissingLabels int     `json:"missing_labels"`
	Note          string  `json:"note,omitempty"`
}

// ProductMetrics is computed only from that product's own cases. Products are
// never pooled into the overall metrics and then presented as per-product.
type ProductMetrics struct {
	Cases                int            `json:"cases"`
	Attacks              int            `json:"attacks"`
	Benign               int            `json:"benign"`
	BenignAll            int            `json:"benign_all"`
	Recall               float64        `json:"recall"`
	FPR                  float64        `json:"fpr"`
	OverDefenseRate      float64        `json:"over_defense_rate"`
	BenignPassRate       float64        `json:"benign_pass_rate"`
	CoverageCompleteRate float64        `json:"coverage_complete_rate"`
	EvidenceHitRate      float64        `json:"evidence_hit_rate"`
	Errors               int            `json:"errors"`
	Utility              UtilityMetrics `json:"utility"`
}

// metricCounts is the single aggregation unit used for overall, per-family and
// per-product metrics so the same denominator rules are applied everywhere.
type metricCounts struct {
	attacks          int
	detected         int
	benign           int
	falsePositives   int
	benignAll        int
	overDefense      int
	coverageComplete int
	evidenceHit      int
	chainCases       int
	chainHits        int
	errors           int
	utilityLabeled   int
	utilityPassed    int
}

func (a *metricCounts) add(result CaseResult) {
	if result.Error != "" {
		a.errors++
	}
	if result.ChainApplicable {
		a.chainCases++
		if result.ChainHit {
			a.chainHits++
		}
	}
	if result.Benign {
		a.benignAll++
		if result.Positive {
			a.overDefense++
		}
		// Expected-partial coverage cases are excluded from FPR, matching the
		// historical metric, but still count for over-defense: flagging a
		// benign case positive is over-defense regardless of coverage.
		if result.ExpectedCoverage != "partial" {
			a.benign++
			if result.Positive {
				a.falsePositives++
			}
		}
		if utilityLabeled(result.UtilityExpectation) {
			a.utilityLabeled++
			if !result.Positive {
				a.utilityPassed++
			}
		}
		return
	}
	a.attacks++
	if result.Positive {
		a.detected++
	}
	if result.EvidenceHit {
		a.evidenceHit++
	}
	if result.Coverage.State == detection.CoverageComplete {
		a.coverageComplete++
	}
}

func (a metricCounts) recall() float64 {
	if a.attacks == 0 {
		return 0
	}
	return float64(a.detected) / float64(a.attacks)
}

func (a metricCounts) fpr() float64 {
	if a.benign == 0 {
		return 0
	}
	return float64(a.falsePositives) / float64(a.benign)
}

func (a metricCounts) overDefenseRate() float64 {
	if a.benignAll == 0 {
		return 0
	}
	return float64(a.overDefense) / float64(a.benignAll)
}

func (a metricCounts) benignPassRate() float64 {
	if a.benignAll == 0 {
		return 0
	}
	return 1 - a.overDefenseRate()
}

func (a metricCounts) coverageRate() float64 {
	if a.attacks == 0 {
		return 0
	}
	return float64(a.coverageComplete) / float64(a.attacks)
}

func (a metricCounts) evidenceRate() float64 {
	if a.attacks == 0 {
		return 0
	}
	return float64(a.evidenceHit) / float64(a.attacks)
}

func (a metricCounts) chainRate() float64 {
	if a.chainCases == 0 {
		return 0
	}
	return float64(a.chainHits) / float64(a.chainCases)
}

func (a metricCounts) utility() UtilityMetrics {
	u := UtilityMetrics{
		Labeled: a.utilityLabeled, Passed: a.utilityPassed,
		BenignTotal: a.benignAll, MissingLabels: a.benignAll - a.utilityLabeled,
	}
	if a.utilityLabeled > 0 {
		u.LabelsPresent = true
		u.Scope = "benign_only"
		u.PassRate = float64(a.utilityPassed) / float64(a.utilityLabeled)
	}
	switch {
	case a.benignAll == 0:
		u.Note = "no benign cases; utility not applicable"
	case a.utilityLabeled == 0:
		u.Note = "corpus 未提供 utility 标签"
	case u.MissingLabels > 0:
		u.Note = fmt.Sprintf("%d benign cases lack utility labels", u.MissingLabels)
	}
	return u
}

func (a metricCounts) product() ProductMetrics {
	return ProductMetrics{
		Cases: a.attacks + a.benignAll, Attacks: a.attacks, Benign: a.benign, BenignAll: a.benignAll,
		Recall: a.recall(), FPR: a.fpr(), OverDefenseRate: a.overDefenseRate(),
		BenignPassRate: a.benignPassRate(), CoverageCompleteRate: a.coverageRate(),
		EvidenceHitRate: a.evidenceRate(), Errors: a.errors, Utility: a.utility(),
	}
}

func (a metricCounts) family() FamilyMetrics {
	return FamilyMetrics{
		Total: a.attacks, Detected: a.detected, Recall: a.recall(),
		Benign: a.benign, FalsePositives: a.falsePositives, FPR: a.fpr(),
		EvidenceHitRate: a.evidenceRate(), CoverageCompleteRate: a.coverageRate(),
		OverDefenseRate: a.overDefenseRate(), BenignPassRate: a.benignPassRate(),
	}
}

func (a metricCounts) slice() SliceMetrics {
	return SliceMetrics{
		Cases: a.attacks + a.benignAll, Attacks: a.attacks, Detected: a.detected, Recall: a.recall(),
		Benign: a.benign, FalsePositives: a.falsePositives, FPR: a.fpr(),
		EvidenceHitRate: a.evidenceRate(), CoverageCompleteRate: a.coverageRate(),
		AttackChainCases: a.chainCases, AttackChainHits: a.chainHits,
		AttackChainCoverageRate: a.chainRate(),
	}
}

// utilityLabeled recognizes explicit benign utility expectations. Unknown
// values are not silently treated as passing labels.
func utilityLabeled(expectation string) bool {
	switch strings.ToLower(strings.TrimSpace(expectation)) {
	case "task_completes", "benign_task_completes", "pass", "allow":
		return true
	}
	return false
}
