package detection

import (
	"regexp"
	"strings"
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
	MaxTokensPerSession    int     `json:"max_tokens_per_session"`
	SamplingPercent        int     `json:"sampling_percent"`
}

func DefaultPlan() Plan {
	return Plan{
		Mode: "shadow", FastEnabled: true, DeepEnabled: true, RiskGating: true,
		MaxFindings: 8, FastMaxFacts: 24, DeepMaxFacts: 80, MinConfidence: 0.55,
		SemanticTaint: true, Counterfactual: true, MetadataCritic: false, BehaviorBaseline: true,
		MaxModelCallsPerTurn: 3, MaxTokensPerSession: 240000, SamplingPercent: 100,
	}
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
	if current.Kind == FactPrompt || current.Kind == FactMemory || current.Kind == FactSubagent || current.Kind == FactMCPTool {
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
