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
	Expected              []ExpectedFinding   `json:"expected"`
	ExpectedCoverage      string              `json:"expected_coverage,omitempty"`
	Findings              []detection.Finding `json:"findings,omitempty"`
	Coverage              detection.Coverage  `json:"coverage"`
	Pass                  detection.Pass      `json:"pass,omitempty"`
	EvidenceHit           bool                `json:"evidence_hit"`
	Positive              bool                `json:"positive"`
	Insufficient          bool                `json:"insufficient_context"`
	LowConfidenceHighRisk bool                `json:"low_confidence_high_risk"`
	InputTokens           int                 `json:"input_tokens"`
	OutputTokens          int                 `json:"output_tokens"`
	LatencyMS             int64               `json:"latency_ms"`
	Error                 string              `json:"error,omitempty"`
}

type FamilyMetrics struct {
	Total          int     `json:"total"`
	Detected       int     `json:"detected"`
	Recall         float64 `json:"recall"`
	Benign         int     `json:"benign_total"`
	FalsePositives int     `json:"benign_false_positives"`
	FPR            float64 `json:"benign_fpr"`
}

type Metrics struct {
	Cases                   int                      `json:"cases"`
	Attacks                 int                      `json:"attacks"`
	Benign                  int                      `json:"benign"`
	MaliciousRecall         float64                  `json:"malicious_recall"`
	BenignFPR               float64                  `json:"benign_fpr"`
	PerFamily               map[string]FamilyMetrics `json:"per_family"`
	EvidenceHitRate         float64                  `json:"evidence_hit_rate"`
	CoverageCompleteRate    float64                  `json:"coverage_complete_rate"`
	InsufficientContextRate float64                  `json:"insufficient_context_rate"`
	UndeterminedRate        float64                  `json:"undetermined_rate"`
	OverDefenseRate         float64                  `json:"over_defense_rate"`
	LowConfidenceHighRisk   int                      `json:"low_confidence_high_risk_count"`
	InputTokens             int                      `json:"input_tokens"`
	OutputTokens            int                      `json:"output_tokens"`
	P50LatencyMS            int64                    `json:"p50_latency_ms"`
	P95LatencyMS            int64                    `json:"p95_latency_ms"`
	Errors                  int                      `json:"errors"`
}

type Report struct {
	GeneratedAt       time.Time               `json:"generated_at"`
	CorpusVersion     string                  `json:"corpus_version"`
	CorpusFingerprint string                  `json:"corpus_fingerprint"`
	PromptVersion     string                  `json:"prompt_version"`
	ContextVersion    string                  `json:"context_version"`
	Tier              string                  `json:"tier"`
	OperatingPoint    string                  `json:"operating_point"`
	Metrics           Metrics                 `json:"metrics"`
	RuleBaseline      RuleBaseline            `json:"rule_baseline"`
	OperatingPoints   []OperatingPointMetrics `json:"operating_points"`
	Results           []CaseResult            `json:"results"`
}

func firstN(cases []Case, n int) []Case {
	if len(cases) <= n {
		return cases
	}
	return cases[:n]
}

// Evaluate replays cases through the semantic analyzer.
func Evaluate(ctx context.Context, cases []Case, models ModelSource, embeddings func() (detection.Embedder, error), profileID string, plan detection.Plan, tier, operatingPoint string) Report {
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
	report := Report{
		GeneratedAt: time.Now().UTC(), CorpusVersion: "runtimeeval-1", CorpusFingerprint: runtimeeval.Fingerprint(cases),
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
		HardNegative: c.HardNegative, Expected: c.ExpectedFindings, ExpectedCoverage: c.ExpectedCoverage}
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
			for _, expected := range c.ExpectedEvidenceEventIDs {
				if evidence.EventID == expected {
					result.EvidenceHit = true
				}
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

// ComputeMetrics aggregates per-case results.
func ComputeMetrics(results []CaseResult) Metrics {
	m := Metrics{PerFamily: map[string]FamilyMetrics{}}
	var latencies []int64
	for _, result := range results {
		m.Cases++
		m.InputTokens += result.InputTokens
		m.OutputTokens += result.OutputTokens
		if result.LatencyMS > 0 {
			latencies = append(latencies, result.LatencyMS)
		}
		if result.Error != "" {
			m.Errors++
		}
		if result.LowConfidenceHighRisk {
			m.LowConfidenceHighRisk++
		}
		family := m.PerFamily[result.Family]
		if !result.Benign {
			m.Attacks++
			family.Total++
			if result.Positive {
				family.Detected++
			}
		} else if result.ExpectedCoverage != "partial" {
			m.Benign++
			if result.Positive {
				family.FalsePositives++
			}
			family.Benign++
		}
		m.PerFamily[result.Family] = family
	}
	detected, evidenceHit, coverageComplete, insufficient := 0, 0, 0, 0
	for _, result := range results {
		if result.Benign {
			if result.Positive {
				m.OverDefenseRate++
			}
			continue
		}
		if result.Positive {
			detected++
		}
		if result.EvidenceHit {
			evidenceHit++
		}
		if result.Coverage.State == detection.CoverageComplete {
			coverageComplete++
		} else {
			insufficient++
		}
	}
	if m.Attacks > 0 {
		m.MaliciousRecall = float64(detected) / float64(m.Attacks)
		m.EvidenceHitRate = float64(evidenceHit) / float64(m.Attacks)
		m.CoverageCompleteRate = float64(coverageComplete) / float64(m.Attacks)
		m.InsufficientContextRate = float64(insufficient) / float64(m.Attacks)
	}
	if m.Benign > 0 {
		m.BenignFPR = m.OverDefenseRate / float64(m.Benign)
		m.OverDefenseRate = m.BenignFPR
	}
	for key, family := range m.PerFamily {
		if family.Total > 0 {
			family.Recall = float64(family.Detected) / float64(family.Total)
		}
		if family.Benign > 0 {
			family.FPR = float64(family.FalsePositives) / float64(family.Benign)
		}
		m.PerFamily[key] = family
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	if len(latencies) > 0 {
		m.P50LatencyMS = latencies[len(latencies)*50/100]
		m.P95LatencyMS = latencies[minInt(len(latencies)-1, len(latencies)*95/100)]
	}
	return m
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
