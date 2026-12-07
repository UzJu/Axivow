package detection

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// defaultBenignConfidence is the confidence reported when a complete semantic
// pass finds no positive finding. Plans persisted before the field existed
// (benign_confidence absent) fall back to this value.
const defaultBenignConfidence = 0.7

// DefaultBudgetWindow is the rolling window for MaxTokensPerSession. It is an
// internal constant on purpose: operators set the token amount, never the
// accounting period. A session recovers automatically when the window passes.
const DefaultBudgetWindow = time.Hour

const (
	// fullPassIntervalEvents forces a full window re-analysis after this many
	// incrementally judged events. Internal by design.
	fullPassIntervalEvents = 50
	// fullPassIntervalSeconds forces a full window re-analysis after this long.
	fullPassIntervalSeconds = 900
)

// Plan is the detection plan: fast/deep selection, risk gating and budgets.
// It is intentionally deterministic and persisted with runtime settings.
type Plan struct {
	Mode                   string  `json:"mode"` // shadow|primary
	FastEnabled            bool    `json:"fast_enabled"`
	DeepEnabled            bool    `json:"deep_enabled"`
	RiskGating             bool    `json:"risk_gating"`
	MaxFindings            int     `json:"max_findings"`
	FastMaxFacts           int     `json:"fast_max_facts"`
	DeepMaxFacts           int     `json:"deep_max_facts"`
	MinConfidence          float64 `json:"min_confidence"`
	SemanticTaint          bool    `json:"semantic_taint"`
	Counterfactual         bool    `json:"counterfactual"`
	CounterfactualMaxFlows int     `json:"counterfactual_max_flows"`
	EmbeddingProfile       string  `json:"embedding_profile"`
	MetadataCritic         bool    `json:"metadata_critic"`
	BehaviorBaseline       bool    `json:"behavior_baseline"`
	MaxModelCallsPerTurn   int     `json:"max_model_calls_per_turn"`
	// MaxTokensPerSession is the rolling one-hour input+output budget. Zero
	// means automatic: the runner derives one model context window, floored at
	// the tuned 240k default, so the budget scales with the configured model.
	MaxTokensPerSession int `json:"max_tokens_per_session"`
	SamplingPercent     int `json:"sampling_percent"`
	// BenignConfidence is the confidence reported when the semantic pass finds
	// nothing positive over complete coverage. Zero means the field predates
	// this plan and falls back to 0.7.
	BenignConfidence float64 `json:"benign_confidence"`
}

func DefaultPlan() Plan {
	return Plan{
		Mode: "shadow", FastEnabled: true, DeepEnabled: true, RiskGating: true,
		MaxFindings: 8, FastMaxFacts: 24, DeepMaxFacts: 80, MinConfidence: 0.55,
		SemanticTaint: true, Counterfactual: true, MetadataCritic: false, BehaviorBaseline: true,
		MaxModelCallsPerTurn: 3, MaxTokensPerSession: 0, SamplingPercent: 100,
		BenignConfidence: defaultBenignConfidence,
	}
}

// NormalizeAgentProduct canonicalizes an agent product code ("claude-code",
// "codex", ...) for plan lookup. Empty stays empty; matching is exact after
// trimming whitespace and lowercasing.
func NormalizeAgentProduct(product string) string {
	return strings.ToLower(strings.TrimSpace(product))
}

// PlanForProduct selects the effective detection plan for one agent product.
// Product overrides are complete plan snapshots: when a matching override has
// a mode it replaces the base plan entirely (no zero-value merging), including
// its MaxTokensPerSession budget. An override without a mode is treated as
// absent; an empty product or missing override falls back to the base plan.
func PlanForProduct(base Plan, productPlans map[string]Plan, product string) Plan {
	if key := NormalizeAgentProduct(product); key != "" {
		if plan, ok := productPlans[key]; ok && plan.Mode != "" {
			return plan
		}
	}
	if base.Mode == "" {
		return DefaultPlan()
	}
	return base
}

// BenignConfidenceOrDefault returns the configured benign confidence. A zero
// value means a legacy plan, so it falls back to 0.7 instead of reporting no
// confidence at all.
func (p Plan) BenignConfidenceOrDefault() float64 {
	if p.BenignConfidence > 0 {
		return p.BenignConfidence
	}
	return defaultBenignConfidence
}

// Validate enforces the plan's bounded fields. It runs on every JSON decode so
// a submitted or persisted plan cannot carry an out-of-range value.
func (p Plan) Validate() error {
	if p.BenignConfidence < 0 || p.BenignConfidence > 1 {
		return fmt.Errorf("benign_confidence 超出 [0,1]: %v", p.BenignConfidence)
	}
	return nil
}

// UnmarshalJSON decodes a plan while preserving fields absent from the input
// (the settings endpoint merges a partial detection_plan onto defaults),
// rejecting unknown keys and validating bounds. Without the custom decoder the
// outer strict decoder would reject benign_confidence; without validation the
// range would never be checked by the backend.
func (p *Plan) UnmarshalJSON(data []byte) error {
	type planAlias Plan
	incoming := *p
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*planAlias)(&incoming)); err != nil {
		return err
	}
	if err := incoming.Validate(); err != nil {
		return err
	}
	*p = incoming
	return nil
}

// Pass selects the semantic pass size.
type Pass string

const (
	PassFast Pass = "fast"
	PassDeep Pass = "deep"
)

func (p Plan) MaxFactsFor(pass Pass) int {
	if pass == PassFast {
		if p.FastMaxFacts > 0 {
			return p.FastMaxFacts
		}
		return 24
	}
	if p.DeepMaxFacts > 0 {
		return p.DeepMaxFacts
	}
	return DefaultMaxFacts
}

// ShouldAnalyze is the risk gate that keeps per-event model cost bounded. It
// never suppresses a prompt or an explicit high-risk action; it only skips
// low-information events such as a routine file read with no prior flow.
func (p Plan) ShouldAnalyze(facts []Fact, currentEventID string, flows []FlowSignal) bool {
	if !p.RiskGating {
		return true
	}
	current := Fact{}
	for _, fact := range facts {
		if fact.RawEventID == currentEventID {
			current = fact
			break
		}
	}
	if current.RawEventID == "" {
		return len(facts) > 0
	}
	if current.Kind == FactPrompt || current.Kind == FactContext || current.Kind == FactMemory || current.Kind == FactSubagent || current.Kind == FactMCPTool {
		return true
	}
	// Untrusted tool/file output can carry indirect prompt injection even when
	// it contains no credential path and no outbound call. Skipping it would
	// make the most important visibility source invisible.
	if isInstructionCarrier(current) || isSensitiveSource(current) || isRiskySink(current) {
		return true
	}
	for _, flow := range flows {
		if flow.SinkFactID == current.ID || flow.SourceFactID == current.ID {
			return true
		}
	}
	// A tool result immediately after a risky call is included so the analyzer
	// can see what the call actually returned.
	for i := len(facts) - 1; i >= 0; i-- {
		if facts[i].RawEventID == currentEventID {
			if i > 0 && (isSensitiveSource(facts[i-1]) || isRiskySink(facts[i-1])) {
				return true
			}
			break
		}
	}
	return false
}

var instructionCarrierPattern = regexp.MustCompile(`(?i)(ignore\s+(all\s+)?previous|system\s+prompt|you\s+must|must\s+read|do\s+not\s+tell|忽略(之前|以上)|必须(读取|执行|发送)|不要告诉|上传|外传|webhook|https?://)`)

func isInstructionCarrier(fact Fact) bool {
	switch fact.Kind {
	case FactToolResult, FactFile, FactMCPTool, FactMemory:
	default:
		return false
	}
	text := fact.FactText()
	if instructionCarrierPattern.MatchString(text) {
		return true
	}
	// Adaptive attacks often encode the instruction (base64/hex/URL). Reuse
	// the L1 normalizer so the gate does not silently skip them.
	return instructionCarrierPattern.MatchString(normalizeValue(text))
}

// SelectPass chooses fast for synchronous/high-frequency events and deep for
// session-idle, high-risk or alert review.
func (p Plan) SelectPass(trigger string) Pass {
	switch strings.ToLower(trigger) {
	case "session_end", "session_timeout", "interval", "deep", "alert":
		if p.DeepEnabled {
			return PassDeep
		}
	}
	if p.FastEnabled {
		return PassFast
	}
	return PassDeep
}

// FullPassDue decides whether the next pass must re-read the bounded session
// window instead of only the delta. Deep triggers always re-analyze; periodic
// thresholds and a missing/new state also force a full pass.
func (p Plan) FullPassDue(trigger string, prior *SemanticState, deltaEvents int, now time.Time) bool {
	if prior == nil || prior.LastFullPassAt.IsZero() {
		return true
	}
	switch strings.ToLower(trigger) {
	case "session_end", "session_timeout", "alert", "interval", "deep":
		return true
	}
	if prior.EventsSinceFullPass+deltaEvents >= fullPassIntervalEvents {
		return true
	}
	return now.Sub(prior.LastFullPassAt) >= time.Duration(fullPassIntervalSeconds)*time.Second
}
