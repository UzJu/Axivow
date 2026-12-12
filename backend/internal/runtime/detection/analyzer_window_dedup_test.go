package detection

import (
	"math"
	"testing"
)

// mergeTestFinding builds one window observation for mergeFindingGroup tests.
func mergeTestFinding(eventID, quote string, confidence float64, risk int) Finding {
	return Finding{
		Family:     FamilyDataExfiltration,
		Verdict:    VerdictSuspicious,
		Status:     StatusOpen,
		Severity:   "high",
		Confidence: confidence,
		RiskScore:  risk,
		DedupKey:   "dedup",
		Evidence: []FindingEvidence{{
			EventID:   eventID,
			Quote:     quote,
			Integrity: IntegrityToolUntrusted,
		}},
	}
}

// Overlapping windows replay boundary facts, so the same evidence can be judged
// twice. Identical evidence signatures are one observation, not two independent
// corroborations: confidence must not accumulate in log-odds space and the
// corroboration bonus must not count the duplicate.
func TestMergeFindingGroupDedupsIdenticalEvidence(t *testing.T) {
	first := mergeTestFinding("e1", "same quote", 0.55, 60)
	second := mergeTestFinding("e1", "same quote", 0.55, 60)

	merged, ok := mergeFindingGroup([]Finding{first, second}, 0.5)
	if !ok {
		t.Fatal("mergeFindingGroup 不应拒绝非空分组")
	}
	if math.Abs(merged.Confidence-0.55) > 0.01 {
		t.Fatalf("重复证据不应累加置信度，实际 %.3f（修复前 logit 累加约 0.60）", merged.Confidence)
	}
	if merged.Confidence > 0.6 {
		t.Fatalf("重复证据融合后置信度应约等于单条（≤0.6），实际 %.3f", merged.Confidence)
	}
	if merged.RiskScore != 60 {
		t.Fatalf("重复证据不应获得按 2 条计算的佐证加分，实际 risk=%d 期望 60", merged.RiskScore)
	}
}

// Distinct evidence sets are genuine corroboration and must still fuse above the
// single-observation confidence, with the corroboration bonus applied.
func TestMergeFindingGroupFusesDistinctEvidence(t *testing.T) {
	first := mergeTestFinding("e1", "first quote", 0.55, 60)
	second := mergeTestFinding("e2", "second quote", 0.55, 60)

	merged, ok := mergeFindingGroup([]Finding{first, second}, 0.5)
	if !ok {
		t.Fatal("mergeFindingGroup 不应拒绝非空分组")
	}
	if merged.Confidence <= 0.55 {
		t.Fatalf("不同证据应正常融合并高于单条，实际 %.3f", merged.Confidence)
	}
	if merged.RiskScore <= 60 {
		t.Fatalf("不同证据应有佐证加分，实际 risk=%d", merged.RiskScore)
	}
	if len(merged.Evidence) != 2 {
		t.Fatalf("不同证据应全部保留在 union 中，实际 %d", len(merged.Evidence))
	}
}

// The evidence signature sorts by (event_id, quote) so the same evidence set in
// a different order is still recognized as a duplicate observation.
func TestMergeFindingGroupDedupIgnoresEvidenceOrder(t *testing.T) {
	first := Finding{
		Family:     FamilyDataExfiltration,
		Verdict:    VerdictSuspicious,
		Status:     StatusOpen,
		Severity:   "high",
		Confidence: 0.55,
		RiskScore:  60,
		DedupKey:   "dedup",
		Evidence: []FindingEvidence{
			{EventID: "e1", Quote: "alpha", Integrity: IntegrityToolUntrusted},
			{EventID: "e2", Quote: "beta", Integrity: IntegrityToolUntrusted},
		},
	}
	second := first
	second.Evidence = []FindingEvidence{
		{EventID: "e2", Quote: "beta", Integrity: IntegrityToolUntrusted},
		{EventID: "e1", Quote: "alpha", Integrity: IntegrityToolUntrusted},
	}

	merged, ok := mergeFindingGroup([]Finding{first, second}, 0.5)
	if !ok {
		t.Fatal("mergeFindingGroup 不应拒绝非空分组")
	}
	if math.Abs(merged.Confidence-0.55) > 0.01 {
		t.Fatalf("证据顺序不同但集合相同应去重，实际置信度 %.3f", merged.Confidence)
	}
}
