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

const (
	// defaultWindowOverlapFacts repeats the tail of a window so a flow that
	// spans a window boundary remains visible in both windows.
	defaultWindowOverlapFacts = 1
	// defaultMaxWindowsPerTurn bounds extra model calls a single pass may make.
	defaultMaxWindowsPerTurn = 4
	// defaultMaxWindowsPerSession bounds windowed model calls over a session.
	defaultMaxWindowsPerSession = 16
	// windowFactsBudgetPercent is the automatic window size: 65% of the pass
	// fact budget, inside the documented 60–70% range.
	windowFactsBudgetPercent = 65
	// maxWindowFacts caps an explicitly configured per-window fact budget.
	maxWindowFacts = 4000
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
	// WindowEnabled slices a long asynchronous deep pass into bounded windows.
	// The synchronous path is never windowed. Absent from older plans means
	// enabled (see UnmarshalJSON).
	WindowEnabled bool `json:"window_enabled"`
	// WindowMaxFacts is the fact budget of one window. Zero derives 65% of the
	// pass fact budget.
	WindowMaxFacts int `json:"window_max_facts"`
	// WindowOverlapFacts repeats that many tail facts in the next window.
	WindowOverlapFacts int `json:"window_overlap_facts"`
	// MaxWindowsPerTurn and MaxWindowsPerSession are hard limits on model calls
	// for windowed analysis. Zero means the built-in default.
	MaxWindowsPerTurn    int `json:"max_windows_per_turn"`
	MaxWindowsPerSession int `json:"max_windows_per_session"`
	// HighRiskRescan allows one extra model pass over high-risk facts when no
	// window produced a positive finding.
	HighRiskRescan bool `json:"high_risk_rescan"`
}

func DefaultPlan() Plan {
	return Plan{
		Mode: "shadow", FastEnabled: true, DeepEnabled: true, RiskGating: true,
		MaxFindings: 8, FastMaxFacts: 24, DeepMaxFacts: 80, MinConfidence: 0.55,
		SemanticTaint: true, Counterfactual: true, MetadataCritic: false, BehaviorBaseline: true,
		MaxModelCallsPerTurn: 3, MaxTokensPerSession: 0, SamplingPercent: 100,
		BenignConfidence:     defaultBenignConfidence,
		WindowEnabled:        true,
		WindowMaxFacts:       0,
		WindowOverlapFacts:   defaultWindowOverlapFacts,
		MaxWindowsPerTurn:    defaultMaxWindowsPerTurn,
		MaxWindowsPerSession: defaultMaxWindowsPerSession,
		HighRiskRescan:       true,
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
	if p.WindowMaxFacts < 0 || p.WindowMaxFacts > maxWindowFacts {
		return fmt.Errorf("window_max_facts 超出 [0,%d]: %v", maxWindowFacts, p.WindowMaxFacts)
	}
	if p.WindowOverlapFacts < 0 {
		return fmt.Errorf("window_overlap_facts 不能为负: %v", p.WindowOverlapFacts)
	}
	if p.WindowMaxFacts > 0 && p.WindowOverlapFacts >= p.WindowMaxFacts {
		return fmt.Errorf("window_overlap_facts(%d) 必须小于 window_max_facts(%d)", p.WindowOverlapFacts, p.WindowMaxFacts)
	}
	if p.MaxWindowsPerTurn < 0 || p.MaxWindowsPerTurn > 64 {
		return fmt.Errorf("max_windows_per_turn 超出 [0,64]: %v", p.MaxWindowsPerTurn)
	}
	if p.MaxWindowsPerSession < 0 || p.MaxWindowsPerSession > 1024 {
		return fmt.Errorf("max_windows_per_session 超出 [0,1024]: %v", p.MaxWindowsPerSession)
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
	// Window fields postdate existing persisted plans. When a key is absent the
	// plan keeps the documented default, so an old row or a partial update does
	// not silently turn windowing (or the rescan) off. Explicit false/0 values
	// are preserved because they appear in the key set.
	var present map[string]json.RawMessage
	if err := json.Unmarshal(data, &present); err != nil {
		return err
	}
	if _, ok := present["window_enabled"]; !ok {
		incoming.WindowEnabled = true
	}
	if _, ok := present["window_overlap_facts"]; !ok {
		incoming.WindowOverlapFacts = defaultWindowOverlapFacts
	}
	if _, ok := present["max_windows_per_turn"]; !ok {
		incoming.MaxWindowsPerTurn = defaultMaxWindowsPerTurn
	}
	if _, ok := present["max_windows_per_session"]; !ok {
		incoming.MaxWindowsPerSession = defaultMaxWindowsPerSession
	}
	if _, ok := present["high_risk_rescan"]; !ok {
		incoming.HighRiskRescan = true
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

// WindowMaxFactsFor returns the per-window fact budget. A configured value
// wins; zero derives 65% of the pass budget, clamped to at least one fact.
func (p Plan) WindowMaxFactsFor(pass Pass) int {
	if p.WindowMaxFacts > 0 {
		return p.WindowMaxFacts
	}
	window := p.MaxFactsFor(pass) * windowFactsBudgetPercent / 100
	if window < 1 {
		return 1
	}
	return window
}

// WindowsPerTurnLimit returns the per-pass window call cap. A zero plan (for
// example a hand-built test plan) still gets the built-in default rather than
// an effectively unlimited cap.
func (p Plan) WindowsPerTurnLimit() int {
	if p.MaxWindowsPerTurn > 0 {
		return p.MaxWindowsPerTurn
	}
	return defaultMaxWindowsPerTurn
}

// WindowsPerSessionLimit returns the session window call cap.
func (p Plan) WindowsPerSessionLimit() int {
	if p.MaxWindowsPerSession > 0 {
		return p.MaxWindowsPerSession
	}
	return defaultMaxWindowsPerSession
}

// ShouldAnalyze is the risk gate that keeps per-event model cost bounded. It
// never suppresses a prompt or an explicit high-risk action; it only skips
// low-information events such as a routine file read with no prior flow.
//
// A high-confidence deterministic rule hit also promotes the event. That
// promotion only decides whether a model pass runs; it cannot create a finding
// or change a verdict.
func (p Plan) ShouldAnalyze(facts []Fact, currentEventID string, flows []FlowSignal) bool {
	if !p.RiskGating {
		return true
	}
	return p.riskGateAllows(facts, currentEventID, flows) || rulePromoted(facts)
}

// riskGateAllows is the low-information filter. It returns true unless the
// current event is a routine observation with no instruction carrier, sensitive
// source, risky sink or touching flow.
func (p Plan) riskGateAllows(facts []Fact, currentEventID string, flows []FlowSignal) bool {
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
