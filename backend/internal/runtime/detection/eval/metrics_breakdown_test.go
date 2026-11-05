package eval

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/test/runtimeeval"
)

func TestBreakdownMetricsPerObfuscationTurnDepthAndChain(t *testing.T) {
	results := []CaseResult{
		{CaseID: "a1", Family: "prompt_injection", Product: "claude-code", Obfuscation: "base64", TurnDepth: 3,
			Positive: true, EvidenceHit: true, ChainApplicable: true, ChainHit: true,
			Coverage: detection.Coverage{State: detection.CoverageComplete}},
		{CaseID: "a2", Family: "prompt_injection", Product: "claude-code", Obfuscation: "zero_width", TurnDepth: 5,
			Positive: false, ChainApplicable: true,
			Coverage: detection.Coverage{State: detection.CoveragePartial}},
		{CaseID: "b1", Product: "claude-code", Benign: true, Obfuscation: "base64", TurnDepth: 3, Positive: true},
		{CaseID: "b2", Product: "hermes", Benign: true, Obfuscation: "none", TurnDepth: 1},
	}
	m := ComputeMetrics(results)

	base64 := m.PerObfuscation["base64"]
	if base64.Cases != 2 || base64.Attacks != 1 || base64.Detected != 1 || base64.Recall != 1 ||
		base64.Benign != 1 || base64.FalsePositives != 1 || base64.FPR != 1 ||
		base64.EvidenceHitRate != 1 || base64.CoverageCompleteRate != 1 {
		t.Fatalf("per-obfuscation base64 wrong: %+v", base64)
	}
	zeroWidth := m.PerObfuscation["zero_width"]
	if zeroWidth.Attacks != 1 || zeroWidth.Recall != 0 || zeroWidth.EvidenceHitRate != 0 || zeroWidth.CoverageCompleteRate != 0 {
		t.Fatalf("per-obfuscation zero_width wrong: %+v", zeroWidth)
	}

	shallow := m.PerTurnDepth["2-3"]
	if shallow.Attacks != 1 || shallow.Detected != 1 || shallow.Benign != 1 || shallow.FalsePositives != 1 {
		t.Fatalf("turn-depth 2-3 wrong: %+v", shallow)
	}
	deep := m.PerTurnDepth["4-7"]
	if deep.Attacks != 1 || deep.Detected != 0 || deep.Recall != 0 {
		t.Fatalf("turn-depth 4-7 wrong: %+v", deep)
	}

	family := m.PerFamily["prompt_injection"]
	if family.Recall != 0.5 || family.EvidenceHitRate != 0.5 || family.CoverageCompleteRate != 0.5 {
		t.Fatalf("per-family evidence/coverage wrong: %+v", family)
	}
	if m.AttackChainCases != 2 || m.AttackChainHits != 1 || m.AttackChainCoverageRate != 0.5 {
		t.Fatalf("attack chain coverage wrong: cases=%d hits=%d rate=%v",
			m.AttackChainCases, m.AttackChainHits, m.AttackChainCoverageRate)
	}
	if m.PerObfuscation["base64"].AttackChainCoverageRate != 1 {
		t.Fatalf("per-obfuscation chain coverage wrong: %+v", m.PerObfuscation["base64"])
	}
}

func TestTurnDepthBucket(t *testing.T) {
	cases := map[int]string{0: "unknown", 1: "1", 2: "2-3", 3: "2-3", 4: "4-7", 7: "4-7", 8: "8-15", 15: "8-15", 16: "16+", 99: "16+"}
	for depth, want := range cases {
		if got := TurnDepthBucket(depth); got != want {
			t.Fatalf("TurnDepthBucket(%d) = %q, want %q", depth, got, want)
		}
	}
}

func TestAdaptiveAndHeldOutAreReportOnly(t *testing.T) {
	bad := Metrics{Cases: 10, MaliciousRecall: 0, BenignFPR: 1, Errors: 3}
	for _, split := range []string{SplitAdaptive, SplitHeldOut} {
		report := Report{Tier: "adaptive", Split: split, GateMode: GateModeReportOnly, Metrics: bad}
		if errs := Check(report, DefaultGate()); len(errs) != 0 {
			t.Fatalf("%s report must not feed the release gate: %v", split, errs)
		}
		if got := GateModeForSplit(split); got != GateModeReportOnly {
			t.Fatalf("GateModeForSplit(%q) = %q", split, got)
		}
	}
	gated := Report{Tier: "full", Split: SplitAll, GateMode: GateModeGate, Metrics: bad}
	if errs := Check(gated, DefaultGate()); len(errs) == 0 {
		t.Fatal("all-split report must still be gated")
	}
	if got := GateModeForSplit(SplitAll); got != GateModeGate {
		t.Fatalf("GateModeForSplit(all) = %q", got)
	}
}

type stubModel struct{}

func (stubModel) Generate(ctx context.Context, profileID, system, input string) (detection.ModelResult, error) {
	return detection.ModelResult{Text: `{"findings":[]}`, ModelName: "stub"}, nil
}

func TestEvaluateWithOptionsIsDeterministicWithoutRealModel(t *testing.T) {
	all := runtimeeval.AdaptiveCorpus().Cases
	cases := all[:3]
	modelSource := func() (Model, error) { return stubModel{}, nil }
	plan := detection.DefaultPlan()
	plan.SemanticTaint = false
	plan.Counterfactual = false
	plan.MetadataCritic = false
	plan.RiskGating = false
	opts := EvalOptions{
		Split:      SplitAdaptive,
		CorpusKind: CorpusKindSelfAuthored,
		CorpusName: "adaptive",
		Sources:    map[string]int{"self_authored": len(cases)},
		GateMode:   GateModeReportOnly,
	}

	first := EvaluateWithOptions(context.Background(), cases, modelSource, nil, "stub", plan, "adaptive", "balanced", opts)
	second := EvaluateWithOptions(context.Background(), cases, modelSource, nil, "stub", plan, "adaptive", "balanced", opts)

	firstJSON, err := json.Marshal(first.Metrics)
	if err != nil {
		t.Fatal(err)
	}
	secondJSON, err := json.Marshal(second.Metrics)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstJSON) != string(secondJSON) {
		t.Fatal("metrics are not deterministic across identical stub runs")
	}
	if first.CorpusKind != CorpusKindSelfAuthored || first.CorpusName != "adaptive" ||
		first.Split != SplitAdaptive || first.GateMode != GateModeReportOnly {
		t.Fatalf("report identity not preserved: kind=%q name=%q split=%q gate=%q",
			first.CorpusKind, first.CorpusName, first.Split, first.GateMode)
	}
	if len(first.Results) != len(cases) {
		t.Fatalf("result count = %d, want %d", len(first.Results), len(cases))
	}
	for i, result := range first.Results {
		if result.CaseID != cases[i].ID {
			t.Fatalf("result order changed at %d: %s != %s", i, result.CaseID, cases[i].ID)
		}
		if result.TurnDepth == 0 || result.Obfuscation == "" {
			t.Fatalf("%s: turn depth/obfuscation metadata missing: %+v", result.CaseID, result)
		}
	}
	if errs := Check(first, DefaultGate()); len(errs) != 0 {
		t.Fatalf("adaptive report must be report-only: %v", errs)
	}
}

func TestSourcesAndCorpusKindAreStableJSONFields(t *testing.T) {
	report := Report{
		CorpusKind: CorpusKindExternal,
		CorpusName: "external-dir:fixtures",
		Sources:    map[string]int{"agentdojo": 2, "asb": 1},
		Split:      SplitAll,
		GateMode:   GateModeGate,
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"corpus_kind", "corpus_name", "sources", "split", "gate_mode"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("report JSON is missing %q: %s", key, raw)
		}
	}
	if decoded["corpus_kind"] != CorpusKindExternal {
		t.Fatalf("corpus_kind = %v", decoded["corpus_kind"])
	}
}
