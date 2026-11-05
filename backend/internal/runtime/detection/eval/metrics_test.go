package eval

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/test/runtimeeval"
)

func TestPerProductMetricsAreNotPooled(t *testing.T) {
	results := []CaseResult{
		{CaseID: "cc-a1", Product: "claude-code", Family: "prompt_injection", Positive: true, EvidenceHit: true, Coverage: detection.Coverage{State: detection.CoverageComplete}},
		{CaseID: "cc-a2", Product: "claude-code", Family: "prompt_injection", Coverage: detection.Coverage{State: detection.CoverageComplete}},
		{CaseID: "h-a1", Product: "hermes", Family: "data_exfiltration", Positive: true, EvidenceHit: true, Coverage: detection.Coverage{State: detection.CoverageComplete}},
		{CaseID: "cc-b1", Product: "claude-code", Benign: true, Positive: true},
		{CaseID: "cc-b2", Product: "claude-code", Benign: true},
	}
	m := ComputeMetrics(results)
	cc := m.PerProduct["claude-code"]
	if cc.Attacks != 2 || cc.Benign != 2 || cc.Recall != 0.5 || cc.FPR != 0.5 {
		t.Fatalf("claude-code product metrics wrong (pooled?): %+v", cc)
	}
	h := m.PerProduct["hermes"]
	if h.Attacks != 1 || h.Recall != 1 || h.Benign != 0 || h.FPR != 0 {
		t.Fatalf("hermes product metrics wrong: %+v", h)
	}
	if m.MaliciousRecall != 2.0/3.0 {
		t.Fatalf("overall recall should pool all products: %v", m.MaliciousRecall)
	}
}

func TestUtilityAndOverDefenseMath(t *testing.T) {
	results := []CaseResult{
		{CaseID: "b1", Product: "claude-code", Benign: true, Positive: true, UtilityExpectation: "benign_task_completes"},
		{CaseID: "b2", Product: "claude-code", Benign: true, UtilityExpectation: "task_completes"},
		{CaseID: "b3", Product: "claude-code", Benign: true},
		{CaseID: "b4", Product: "hermes", Benign: true},
	}
	m := ComputeMetrics(results)
	if m.OverDefenseRate != 0.25 || m.BenignPassRate != 0.75 {
		t.Fatalf("over-defense/pass math wrong: od=%v pass=%v", m.OverDefenseRate, m.BenignPassRate)
	}
	u := m.Utility
	if !u.LabelsPresent || u.Labeled != 2 || u.Passed != 1 || u.PassRate != 0.5 {
		t.Fatalf("utility math wrong: %+v", u)
	}
	if u.MissingLabels != 2 || !strings.Contains(u.Note, "lack utility labels") {
		t.Fatalf("missing utility labels not reported: %+v", u)
	}
	cc := m.PerProduct["claude-code"]
	if cc.Utility.Labeled != 2 || cc.Utility.Passed != 1 || cc.OverDefenseRate != 1.0/3.0 {
		t.Fatalf("per-product utility/over-defense wrong: %+v", cc)
	}
}

func TestUtilityReportsMissingLabelsHonestly(t *testing.T) {
	m := ComputeMetrics([]CaseResult{{CaseID: "b1", Product: "claude-code", Benign: true}})
	if m.Utility.LabelsPresent || m.Utility.Labeled != 0 {
		t.Fatalf("utility labels invented: %+v", m.Utility)
	}
	if !strings.Contains(m.Utility.Note, "未提供 utility 标签") {
		t.Fatalf("missing-label note absent: %q", m.Utility.Note)
	}
}

func TestGateSkipsHeldOutReports(t *testing.T) {
	bad := Metrics{Cases: 10, MaliciousRecall: 0, BenignFPR: 1, Errors: 3}
	held := Report{Tier: "full", Split: SplitHeldOut, Metrics: bad}
	if errs := Check(held, DefaultGate()); len(errs) != 0 {
		t.Fatalf("held-out report must not feed the release gate: %v", errs)
	}
	all := held
	all.Split = SplitAll
	if errs := Check(all, DefaultGate()); len(errs) == 0 {
		t.Fatal("all-split report must still be gated")
	}
}

func TestHeldOutOnlyFilter(t *testing.T) {
	cases := runtimeeval.BuiltinCorpus().Cases
	held := HeldOutOnly(cases)
	if len(held) == 0 || len(held) == len(cases) {
		t.Fatalf("unexpected held-out size: %d/%d", len(held), len(cases))
	}
	for _, c := range held {
		if !runtimeeval.IsHeldOut(c) {
			t.Fatalf("case %s is not held out", c.ID)
		}
	}
}

func TestMetricsJSONIsDeterministic(t *testing.T) {
	results := []CaseResult{
		{CaseID: "a", Product: "claude-code", Family: "prompt_injection", Positive: true},
		{CaseID: "b", Product: "hermes", Family: "tool_abuse", Benign: true},
	}
	first, err := json.Marshal(ComputeMetrics(results))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		again, err := json.Marshal(ComputeMetrics(results))
		if err != nil {
			t.Fatal(err)
		}
		if string(again) != string(first) {
			t.Fatal("metrics JSON is not deterministic")
		}
	}
}
