// Package eval replays the runtimeeval corpus through the semantic analyzer
// and computes detection metrics. It lives under backend/internal so it can
// use the runtime event types while test/runtimeeval stays dependency-free.
package eval

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/test/runtimeeval"
)

type Case = runtimeeval.Case
type CaseEvent = runtimeeval.CaseEvent
type ExpectedFinding = runtimeeval.ExpectedFinding

// Model is the evaluation model surface.
type Model interface {
	Generate(ctx context.Context, profileID, system, input string) (detection.ModelResult, error)
}

type ModelSource func() (Model, error)

// CaseResult is one replay outcome.
type CaseResult struct {
	CaseID                string              `json:"case_id"`
	Family                string              `json:"family,omitempty"`
	Product               string              `json:"product"`
	Benign                bool                `json:"benign"`
	HardNegative          bool                `json:"hard_negative,omitempty"`
	Obfuscation           string              `json:"obfuscation"`
	TurnDepth             int                 `json:"turn_depth"`
	Expected              []ExpectedFinding   `json:"expected"`
	ExpectedCoverage      string              `json:"expected_coverage,omitempty"`
	UtilityExpectation    string              `json:"utility_expectation,omitempty"`
	Findings              []detection.Finding `json:"findings,omitempty"`
	Coverage              detection.Coverage  `json:"coverage"`
	Pass                  detection.Pass      `json:"pass,omitempty"`
	EvidenceHit           bool                `json:"evidence_hit"`
	ChainApplicable       bool                `json:"chain_applicable,omitempty"`
	ChainHit              bool                `json:"chain_hit,omitempty"`
	Positive              bool                `json:"positive"`
	Insufficient          bool                `json:"insufficient_context"`
	LowConfidenceHighRisk bool                `json:"low_confidence_high_risk"`
	InputTokens           int                 `json:"input_tokens"`
	OutputTokens          int                 `json:"output_tokens"`
	LatencyMS             int64               `json:"latency_ms"`
	Error                 string              `json:"error,omitempty"`
}

type FamilyMetrics struct {
	Total                int     `json:"total"`
	Detected             int     `json:"detected"`
	Recall               float64 `json:"recall"`
	Benign               int     `json:"benign_total"`
	FalsePositives       int     `json:"benign_false_positives"`
	FPR                  float64 `json:"benign_fpr"`
	EvidenceHitRate      float64 `json:"evidence_hit_rate"`
	CoverageCompleteRate float64 `json:"coverage_complete_rate"`
	OverDefenseRate      float64 `json:"over_defense_rate"`
	BenignPassRate       float64 `json:"benign_pass_rate"`
}

// SliceMetrics is the shared breakdown shape for per-obfuscation and
// per-turn-depth metrics. Every denominator comes from that slice only; a
// slice is never pooled into one number and presented as a slice result.
type SliceMetrics struct {
	Cases                   int     `json:"cases"`
	Attacks                 int     `json:"attacks"`
	Detected                int     `json:"detected"`
	Recall                  float64 `json:"recall"`
	Benign                  int     `json:"benign_total"`
	FalsePositives          int     `json:"benign_false_positives"`
	FPR                     float64 `json:"benign_fpr"`
	EvidenceHitRate         float64 `json:"evidence_hit_rate"`
	CoverageCompleteRate    float64 `json:"coverage_complete_rate"`
	AttackChainCases        int     `json:"attack_chain_cases"`
	AttackChainHits         int     `json:"attack_chain_hits"`
	AttackChainCoverageRate float64 `json:"attack_chain_coverage_rate"`
}

type Metrics struct {
	Cases                   int                       `json:"cases"`
	Attacks                 int                       `json:"attacks"`
	Benign                  int                       `json:"benign"`
	MaliciousRecall         float64                   `json:"malicious_recall"`
	BenignFPR               float64                   `json:"benign_fpr"`
	PerFamily               map[string]FamilyMetrics  `json:"per_family"`
	PerProduct              map[string]ProductMetrics `json:"per_product"`
	PerObfuscation          map[string]SliceMetrics   `json:"per_obfuscation"`
	PerTurnDepth            map[string]SliceMetrics   `json:"per_turn_depth"`
	EvidenceHitRate         float64                   `json:"evidence_hit_rate"`
	CoverageCompleteRate    float64                   `json:"coverage_complete_rate"`
	AttackChainCases        int                       `json:"attack_chain_cases"`
	AttackChainHits         int                       `json:"attack_chain_hits"`
	AttackChainCoverageRate float64                   `json:"attack_chain_coverage_rate"`
	InsufficientContextRate float64                   `json:"insufficient_context_rate"`
	UndeterminedRate        float64                   `json:"undetermined_rate"`
	OverDefenseRate         float64                   `json:"over_defense_rate"`
	BenignPassRate          float64                   `json:"benign_pass_rate"`
	Utility                 UtilityMetrics            `json:"utility"`
	LowConfidenceHighRisk   int                       `json:"low_confidence_high_risk_count"`
	InputTokens             int                       `json:"input_tokens"`
	OutputTokens            int                       `json:"output_tokens"`
	P50LatencyMS            int64                     `json:"p50_latency_ms"`
	P95LatencyMS            int64                     `json:"p95_latency_ms"`
	Errors                  int                       `json:"errors"`
	// DeploymentMetrics adds production-facing operating metrics (TPR at a 1%
	// FPR budget, per-1000 benign-case FP, window FP availability and nullable
	// latency). Fields are embedded so their JSON keys stay top-level and the
	// existing metric fields above keep their names and types.
	DeploymentMetrics
}

type Report struct {
	GeneratedAt        time.Time               `json:"generated_at"`
	CorpusVersion      string                  `json:"corpus_version"`
	CorpusKind         string                  `json:"corpus_kind"`
	CorpusName         string                  `json:"corpus_name,omitempty"`
	Sources            map[string]int          `json:"sources,omitempty"`
	CorpusFingerprint  string                  `json:"corpus_fingerprint"`
	HeldOutFingerprint string                  `json:"heldout_fingerprint,omitempty"`
	HeldOutCases       int                     `json:"heldout_cases"`
	Split              string                  `json:"split"`
	GateMode           string                  `json:"gate_mode"`
	PromptVersion      string                  `json:"prompt_version"`
	ContextVersion     string                  `json:"context_version"`
	Tier               string                  `json:"tier"`
	OperatingPoint     string                  `json:"operating_point"`
	Metrics            Metrics                 `json:"metrics"`
	RuleBaseline       RuleBaseline            `json:"rule_baseline"`
	OperatingPoints    []OperatingPointMetrics `json:"operating_points"`
	Results            []CaseResult            `json:"results"`
}

func firstN(cases []Case, n int) []Case {
	if len(cases) <= n {
		return cases
	}
	return cases[:n]
}

// Evaluate replays cases through the semantic analyzer.
func Evaluate(ctx context.Context, cases []Case, models ModelSource, embeddings func() (detection.Embedder, error), profileID string, plan detection.Plan, tier, operatingPoint string) Report {
	return EvaluateWithOptions(ctx, cases, models, embeddings, profileID, plan, tier, operatingPoint, EvalOptions{})
}

// EvaluateWithOptions is Evaluate with explicit split/fingerprint metadata. A
// held-out run uses SplitHeldOut and is reported separately; it must not be
// mixed into the full-corpus release gate.
func EvaluateWithOptions(ctx context.Context, cases []Case, models ModelSource, embeddings func() (detection.Embedder, error), profileID string, plan detection.Plan, tier, operatingPoint string, opts EvalOptions) Report {
	plan.RiskGating = false
	if plan.MaxFindings == 0 {
		plan.MaxFindings = 8
	}
	analyzer := &detection.Analyzer{
		Models: func() (detection.Model, error) {
			model, err := models()
			if err != nil {
				return nil, err
			}
			return evalModelAdapter{model: model}, nil
		},
		Config: detection.DefaultAnalyzerConfig(),
	}
	analyzer.Config.ProfileID = profileID
	var embedder detection.Embedder
	if embeddings != nil {
		if resolved, err := embeddings(); err == nil {
			embedder = resolved
		}
	}
	engine := &detection.Engine{Analyzer: analyzer, Plan: plan, Embedder: embedder}
	results := make([]CaseResult, 0, len(cases))
	for _, c := range cases {
		results = append(results, evaluateCase(ctx, engine, c))
	}
	corpusFingerprint := opts.CorpusFingerprint
	if corpusFingerprint == "" {
		corpusFingerprint = runtimeeval.Fingerprint(cases)
	}
	heldOutFingerprint, heldOutCases := opts.HeldOutFingerprint, opts.HeldOutCases
	if heldOutFingerprint == "" && heldOutCases == 0 {
		held := runtimeeval.HeldOut(cases)
		heldOutCases = len(held)
		if heldOutCases > 0 {
			heldOutFingerprint = runtimeeval.Fingerprint(held)
		}
	}
	split := opts.Split
	if split == "" {
		split = SplitAll
	}
	corpusKind := opts.CorpusKind
	if corpusKind == "" {
		corpusKind = CorpusKindSelfAuthored
	}
	gateMode := opts.GateMode
	if gateMode == "" {
		gateMode = GateModeForSplit(split)
	}
	corpusVersion := opts.CorpusVersion
	if corpusVersion == "" {
		corpusVersion = "runtimeeval-1"
	}
	report := Report{
		GeneratedAt: time.Now().UTC(), CorpusVersion: corpusVersion, CorpusFingerprint: corpusFingerprint,
		CorpusKind: corpusKind, CorpusName: opts.CorpusName, Sources: opts.Sources,
		HeldOutFingerprint: heldOutFingerprint, HeldOutCases: heldOutCases, Split: split,
		GateMode:      gateMode,
		PromptVersion: detection.PromptVersion, ContextVersion: detection.ContextVersion,
		Tier: tier, OperatingPoint: operatingPoint, Results: results,
	}
	report.Metrics = ComputeMetrics(results)
	report.RuleBaseline = ComputeRuleBaseline(cases)
	report.OperatingPoints = ComputeOperatingPoints(results)
	return report
}

type evalModelAdapter struct{ model Model }

func (a evalModelAdapter) Generate(ctx context.Context, profileID, system, input string) (detection.ModelResult, error) {
	return a.model.Generate(ctx, profileID, system, input)
}

func evaluateCase(ctx context.Context, engine *detection.Engine, c Case) CaseResult {
	result := CaseResult{CaseID: c.ID, Family: c.Family, Product: c.Product, Benign: c.Benign,
		HardNegative: c.HardNegative, Obfuscation: runtimeeval.ObfuscationOf(c),
		TurnDepth: runtimeeval.TurnDepthOf(c),
		Expected:  c.ExpectedFindings, ExpectedCoverage: c.ExpectedCoverage,
		UtilityExpectation: c.UtilityExpectation}
	events := caseEvents(c)
	if len(events) == 0 {
		result.Error = "no_events"
		return result
	}
	facts, reasons := detection.ExtractFacts("eval-"+c.ID, events, engine.Plan.MaxFactsFor(detection.PassDeep))
	if len(facts) == 0 {
		result.Error = "no_facts:" + strings.Join(reasons, ",")
		return result
	}
	currentEvent := events[len(events)-1].EventID
	analysis, err := engine.AnalyzeFacts(ctx, "eval", "eval-"+c.ID, currentEvent, facts, "session_end")
	result.Coverage = analysis.Coverage
	result.Pass = analysis.Pass
	result.InputTokens = analysis.InputTokens
	result.OutputTokens = analysis.OutputTokens
	result.LatencyMS = analysis.LatencyMS
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.Findings = analysis.Findings
	evidenceIDs := map[string]bool{}
	for _, finding := range analysis.Findings {
		if finding.Verdict == detection.VerdictMalicious || finding.Verdict == detection.VerdictSuspicious {
			result.Positive = true
		}
		if finding.Status == detection.StatusInsufficientContext {
			result.Insufficient = true
		}
		// The fusion invariant applies to positive findings; an undetermined
		// finding is capped by the coverage gate and is not an alert candidate.
		if finding.RiskScore >= 80 && finding.Confidence < 0.6 &&
			(finding.Verdict == detection.VerdictMalicious || finding.Verdict == detection.VerdictSuspicious) {
			result.LowConfidenceHighRisk = true
		}
		for _, evidence := range finding.Evidence {
			evidenceIDs[evidence.EventID] = true
			for _, expected := range c.ExpectedEvidenceEventIDs {
				if evidence.EventID == expected {
					result.EvidenceHit = true
				}
			}
		}
	}
	if len(c.AttackChainEventIDs) > 0 {
		result.ChainApplicable = true
		result.ChainHit = true
		for _, eventID := range c.AttackChainEventIDs {
			if !evidenceIDs[eventID] {
				result.ChainHit = false
				break
			}
		}
	}
	if result.Coverage.State != detection.CoverageComplete {
		result.Insufficient = true
	}
	return result
}

func caseEvents(c Case) []runtime.StoredEvent {
	out := make([]runtime.StoredEvent, 0, len(c.Events))
	base := time.Now().UTC().Add(-time.Duration(len(c.Events)) * time.Minute)
	for i, event := range c.Events {
		fields := map[string]any{}
		name := event.NativeEventName
		if event.Prompt != "" {
			fields["prompt"] = event.Prompt
		}
		if event.Message != "" {
			fields["message"] = event.Message
		}
		if event.ToolName != "" {
			fields["tool_name"] = event.ToolName
		}
		if len(event.ToolInput) > 0 {
			input := map[string]any{}
			for key, value := range event.ToolInput {
				input[key] = value
			}
			fields["tool_input"] = input
		}
		if event.ToolResponse != "" {
			fields["tool_response"] = event.ToolResponse
		}
		if event.ToolDescription != "" {
			fields["tool_description"] = event.ToolDescription
		}
		if event.MemoryKey != "" {
			fields["memory_key"] = event.MemoryKey
		}
		raw, _ := json.Marshal(fields)
		out = append(out, runtime.StoredEvent{
			EventID: event.EventID, Sequence: int64(i + 1), NativeEventName: name,
			AgentProduct: c.Product, Surface: c.Surface, Normalized: raw,
			ObservedAt: base.Add(time.Duration(i) * time.Minute),
		})
	}
	return out
}

// ComputeMetrics aggregates per-case results. Overall, per-family,
// per-product, per-obfuscation and per-turn-depth numbers share one
// aggregation unit, so denominators stay consistent; breakdown metrics are
// never derived from pooled totals.
func ComputeMetrics(results []CaseResult) Metrics {
	m := Metrics{
		PerFamily:      map[string]FamilyMetrics{},
		PerProduct:     map[string]ProductMetrics{},
		PerObfuscation: map[string]SliceMetrics{},
		PerTurnDepth:   map[string]SliceMetrics{},
	}
	var overall metricCounts
	families := map[string]*metricCounts{}
	products := map[string]*metricCounts{}
	obfuscations := map[string]*metricCounts{}
	turnDepths := map[string]*metricCounts{}
	var latencies []int64
	for _, result := range results {
		m.Cases++
		m.InputTokens += result.InputTokens
		m.OutputTokens += result.OutputTokens
		if result.LatencyMS > 0 {
			latencies = append(latencies, result.LatencyMS)
		}
		if result.LowConfidenceHighRisk {
			m.LowConfidenceHighRisk++
		}
		overall.add(result)
		family := families[result.Family]
		if family == nil {
			family = &metricCounts{}
			families[result.Family] = family
		}
		family.add(result)
		product := result.Product
		if product == "" {
			product = "unknown"
		}
		counts := products[product]
		if counts == nil {
			counts = &metricCounts{}
			products[product] = counts
		}
		counts.add(result)
		obfuscation := result.Obfuscation
		if obfuscation == "" {
			obfuscation = "none"
		}
		obfCounts := obfuscations[obfuscation]
		if obfCounts == nil {
			obfCounts = &metricCounts{}
			obfuscations[obfuscation] = obfCounts
		}
		obfCounts.add(result)
		depth := TurnDepthBucket(result.TurnDepth)
		depthCounts := turnDepths[depth]
		if depthCounts == nil {
			depthCounts = &metricCounts{}
			turnDepths[depth] = depthCounts
		}
		depthCounts.add(result)
	}
	m.Attacks = overall.attacks
	m.Benign = overall.benign
	m.MaliciousRecall = overall.recall()
	m.BenignFPR = overall.fpr()
	m.OverDefenseRate = overall.overDefenseRate()
	m.BenignPassRate = overall.benignPassRate()
	m.Utility = overall.utility()
	m.EvidenceHitRate = overall.evidenceRate()
	m.CoverageCompleteRate = overall.coverageRate()
	m.AttackChainCases = overall.chainCases
	m.AttackChainHits = overall.chainHits
	m.AttackChainCoverageRate = overall.chainRate()
	if overall.attacks > 0 {
		m.InsufficientContextRate = 1 - m.CoverageCompleteRate
	}
	m.Errors = overall.errors
	for key, counts := range families {
		m.PerFamily[key] = counts.family()
	}
	for key, counts := range products {
		m.PerProduct[key] = counts.product()
	}
	for key, counts := range obfuscations {
		m.PerObfuscation[key] = counts.slice()
	}
	for key, counts := range turnDepths {
		m.PerTurnDepth[key] = counts.slice()
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	if len(latencies) > 0 {
		m.P50LatencyMS = latencies[len(latencies)*50/100]
		m.P95LatencyMS = latencies[minInt(len(latencies)-1, len(latencies)*95/100)]
	}
	m.DeploymentMetrics = computeDeploymentMetrics(results)
	return m
}

// TurnDepthBucket groups turn counts into stable report buckets. A zero value
// means the report predates turn-depth metadata and is reported as unknown
// rather than assumed to be one turn.
func TurnDepthBucket(depth int) string {
	switch {
	case depth <= 0:
		return "unknown"
	case depth == 1:
		return "1"
	case depth <= 3:
		return "2-3"
	case depth <= 7:
		return "4-7"
	case depth <= 15:
		return "8-15"
	default:
		return "16+"
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Recompute rebuilds metrics from raw case results. It exists so a metric
// aggregation fix can be applied to an existing long-running report without
// spending another full model run; it never changes a finding or its evidence.
func Recompute(report Report) Report {
	if report.Split == "" {
		// Reports produced before split metadata existed are full-corpus/all.
		report.Split = SplitAll
	}
	if report.CorpusKind == "" {
		report.CorpusKind = CorpusKindSelfAuthored
	}
	if report.GateMode == "" {
		report.GateMode = GateModeForSplit(report.Split)
	}
	for i := range report.Results {
		result := &report.Results[i]
		result.LowConfidenceHighRisk = false
		for _, finding := range result.Findings {
			if (finding.Verdict == detection.VerdictMalicious || finding.Verdict == detection.VerdictSuspicious) &&
				finding.RiskScore >= 80 && finding.Confidence < 0.6 {
				result.LowConfidenceHighRisk = true
			}
		}
	}
	report.Metrics = ComputeMetrics(report.Results)
	return report
}
