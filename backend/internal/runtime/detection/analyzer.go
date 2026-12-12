package detection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection/rules"
)

// ErrContextOverflow marks a model call rejected because the packet exceeds the
// provider's real context window. The local character budget is an estimate;
// the analyzer refits the same packet once with a smaller budget when the
// provider disagrees.
var ErrContextOverflow = errors.New("detection_context_overflow")

// ModelResult is the bounded model response used by the analyzer. It carries
// usage metadata separately from text so cost can be attributed without
// parsing the model's output.
type ModelResult struct {
	Text         string
	ModelName    string
	InputTokens  int
	OutputTokens int
}

// Model is the analyzer's only model dependency.
type Model interface {
	Generate(ctx context.Context, profileID, system, input string) (ModelResult, error)
}

// LimitedModel optionally supports a per-call output cap. The synchronous
// judgment uses it to bound generation time without changing the shared
// model profile.
type LimitedModel interface {
	GenerateLimited(ctx context.Context, profileID, system, input string, maxOutputTokens int) (ModelResult, error)
}

// ModelSource resolves the currently configured model on each analysis.
type ModelSource func() (Model, error)

// AnalyzerConfig bounds one semantic pass.
type AnalyzerConfig struct {
	ProfileID       string
	MaxInputTokens  int
	AllowPrompt     bool
	AllowToolInput  bool
	AllowToolResult bool
	CoverageGate    bool
}

func DefaultAnalyzerConfig() AnalyzerConfig {
	return AnalyzerConfig{
		MaxInputTokens: 12000, AllowPrompt: true, AllowToolInput: true,
		AllowToolResult: true, CoverageGate: true,
	}
}

func passMode(sync, incremental bool) string {
	if incremental {
		return "incremental"
	}
	if sync {
		return "sync"
	}
	return "full"
}

// stateHasVisibleGoal reports whether an incremental pass inherits a usable
// user goal from persisted semantic state. A redacted goal exists but its text
// is not sent, so it cannot anchor intent.
func stateHasVisibleGoal(state *SemanticState) bool {
	if state == nil {
		return false
	}
	for _, goal := range state.Goals {
		if !goal.TextRedacted && strings.TrimSpace(goal.Text) != "" {
			return true
		}
	}
	return false
}

// carryPriorClaims merges the persisted goals and constraints into a full-pass
// state. A full pass rewinds the event window; on a long session the prompt is
// no longer inside it, but the user's intent did not disappear. Only visible
// claims are carried, and only goals/constraints: entities and hypotheses are
// rebuilt from the current window so stale derivations do not accumulate.
func carryPriorClaims(state SemanticState, prior *SemanticState) SemanticState {
	if prior == nil {
		return state
	}
	seen := map[string]bool{}
	for _, goal := range state.Goals {
		seen[claimKey(goal.Text)] = true
	}
	for _, goal := range prior.Goals {
		key := claimKey(goal.Text)
		if goal.TextRedacted || key == "" || seen[key] {
			continue
		}
		seen[key] = true
		state.Goals = append(state.Goals, goal)
		if len(state.Goals) >= maxCarriedClaims {
			break
		}
	}
	seen = map[string]bool{}
	for _, constraint := range state.Constraints {
		seen[claimKey(constraint.Text)] = true
	}
	for _, constraint := range prior.Constraints {
		key := claimKey(constraint.Text)
		if constraint.TextRedacted || key == "" || seen[key] {
			continue
		}
		seen[key] = true
		state.Constraints = append(state.Constraints, constraint)
		if len(state.Constraints) >= maxCarriedClaims {
			break
		}
	}
	return state
}

const maxCarriedClaims = 8

func claimKey(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

// Analyzer performs one model call over a bounded fact/graph/state packet and
// returns family-scoped findings. It never executes tools and never trusts the
// context as instructions.
type Analyzer struct {
	Models   ModelSource
	Config   AnalyzerConfig
	Embedder Embedder
	Logger   *slog.Logger
	// Sync selects the compact synchronous judgment prompt/parser: one model
	// call, no retry, no state update. The asynchronous deep pass keeps the
	// full findings contract.
	Sync bool
	// MaxOutputTokens caps the synchronous call even when the resolved profile
	// allows more. Zero keeps the profile value.
	MaxOutputTokens int
	// Incremental marks a delta pass: facts contain only new events and
	// PriorState carries the previous conclusions.
	Incremental bool
	PriorState  *SemanticState
	// WindowReasons records caller-owned input gaps, such as a truncated
	// recent-event window. They extend coverage's truncation reasons; they
	// never fabricate an event.
	WindowReasons []string
}

// AnalyzeResult is the validated semantic result plus usage metadata.
type AnalyzeResult struct {
	Findings     []Finding
	StateUpdate  StateUpdate
	RawOutput    string
	ModelName    string
	InputTokens  int
	OutputTokens int
	LatencyMS    int64
	ContextHash  string
	Coverage     Coverage
	Dropped      int
	ContextJSON  []byte
	State        SemanticState
}

type analyzerDoc struct {
	SchemaVersion string          `json:"schema_version"`
	RequestID     string          `json:"request_id"`
	PassMode      string          `json:"pass_mode"`
	Session       analyzerSession `json:"session"`
	State         SemanticState   `json:"state"`
	Facts         []factView      `json:"facts"`
	Graph         graphView       `json:"graph"`
	Flows         []FlowSignal    `json:"flow_signals,omitempty"`
	// RuleObservations are deterministic local rule hits. They are untrusted
	// clues, may quote visible fact text and never constitute a finding.
	RuleObservations []rules.Observation `json:"rule_observations,omitempty"`
	Baseline         *BaselineProfile    `json:"behavior_baseline,omitempty"`
	Coverage         Coverage            `json:"coverage"`
	Policy           analyzerPolicy      `json:"policy"`
}

type analyzerSession struct {
	ID           string `json:"id"`
	Product      string `json:"agent_product,omitempty"`
	Surface      string `json:"surface,omitempty"`
	CurrentEvent string `json:"current_event_id,omitempty"`
	Pass         string `json:"pass"`
}

type analyzerPolicy struct {
	IntegrityOrder  []string `json:"integrity_order"`
	EvidenceRule    string   `json:"evidence_rule"`
	FindingFamilies []string `json:"finding_families"`
}

type factView struct {
	EventID    string       `json:"event_id"`
	FactID     string       `json:"fact_id"`
	Kind       FactKind     `json:"kind"`
	Actor      Actor        `json:"actor"`
	Integrity  Integrity    `json:"integrity"`
	ObservedAt string       `json:"observed_at"`
	Text       string       `json:"text,omitempty"`
	Tool       *ToolFact    `json:"tool,omitempty"`
	Data       *DataFact    `json:"data,omitempty"`
	Network    *NetworkFact `json:"network,omitempty"`
	Memory     *MemoryFact  `json:"memory,omitempty"`
	Coverage   Coverage     `json:"coverage"`
	// Chunk metadata lets the model see that several facts are windows of the
	// same long event field; each quote must stay inside one of them.
	ParentEventID string `json:"parent_event_id,omitempty"`
	ChunkIndex    int    `json:"chunk_index,omitempty"`
	ChunkCount    int    `json:"chunk_count,omitempty"`
	FieldPath     string `json:"field_path,omitempty"`
	Priority      int    `json:"-"`
	// Current marks the fact extracted from the triggering event. It is
	// internal only: the model must never see which fact is current as a
	// trust hint, but packet fitting must never drop or trim it.
	Current bool `json:"-"`
}

type graphView struct {
	Nodes     []Node   `json:"nodes"`
	Edges     []Edge   `json:"edges"`
	Truncated bool     `json:"truncated"`
	Missing   []string `json:"missing,omitempty"`
}

// Analyze runs one semantic pass. A long asynchronous deep pass is sliced into
// bounded windows; the synchronous path and every fast pass stay a single call
// so inline judgment latency is unchanged.
func (a *Analyzer) Analyze(ctx context.Context, orgID, sessionID, currentEventID string, pass Pass, allFacts []Fact, plan Plan, extractionReasons []string) (AnalyzeResult, error) {
	if len(allFacts) == 0 {
		return AnalyzeResult{}, errors.New("no_facts")
	}
	windowMax := plan.WindowMaxFactsFor(pass)
	if plan.WindowEnabled && !a.Sync && pass == PassDeep && windowMax > 0 && len(allFacts) > windowMax {
		return a.analyzeWindowed(ctx, orgID, sessionID, currentEventID, pass, allFacts, plan, extractionReasons)
	}
	return a.analyzeOnce(ctx, orgID, sessionID, currentEventID, pass, allFacts, allFacts, plan, extractionReasons)
}

// analyzeOnce runs exactly one model call. coverageFacts is the full input
// scope used for coverage, visibility and baseline; allFacts is what this
// packet may contain (a window, or the whole pass). extractionReasons carries
// the fact extraction gaps (unsupported events, budget caps) so coverage
// reflects the whole input scope, not only the facts selected for the model.
func (a *Analyzer) analyzeOnce(ctx context.Context, orgID, sessionID, currentEventID string, pass Pass, allFacts []Fact, coverageFacts []Fact, plan Plan, extractionReasons []string) (AnalyzeResult, error) {
	if len(allFacts) == 0 {
		return AnalyzeResult{}, errors.New("no_facts")
	}
	if len(coverageFacts) == 0 {
		coverageFacts = allFacts
	}
	models := a.Models
	if models == nil {
		return AnalyzeResult{}, errors.New("model_source_missing")
	}
	model, err := models()
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("model_unavailable: %w", err)
	}
	mode := passMode(a.Sync, a.Incremental)
	facts, selectionDropped := selectFacts(allFacts, currentEventID, plan.MaxFactsFor(pass))
	// 选择与打分在原始事实上进行（本地计算）；任何进入模型或派生区的数据
	// 必须走 projectFactsForModel，它是正文外发的唯一投影点。
	modelFacts := projectFactsForModel(facts, a.Config)
	windowModelFacts := projectFactsForModel(allFacts, a.Config)
	coverageModelFacts := projectFactsForModel(coverageFacts, a.Config)
	// 规则线索只从投影后的事实计算：未投影正文不能通过 rule_observations 外发。
	ruleObservations := ruleObservationsForFacts(modelFacts)
	graph := BuildGraph(sessionID, modelFacts, DefaultMaxGraphNodes, DefaultMaxGraphEdges).SliceFor(currentEventID, DefaultMaxGraphNodes, DefaultMaxGraphEdges)
	flowOpts := DefaultFlowOptions()
	flowOpts.EnableSemantic = plan.SemanticTaint
	flowOpts.EnableCounterfactual = plan.Counterfactual
	flowOpts.Embedder = a.Embedder
	flows := ComputeFlowsContext(ctx, modelFacts, flowOpts)
	state := DeriveStateWithVisibility(sessionID, windowModelFacts, flows, a.Config.AllowPrompt)
	if a.Incremental && a.PriorState != nil {
		state = a.PriorState.ModelView()
		state.BuiltFromEvents += len(windowModelFacts)
		state.LastAnalyzedEvent = currentEventID
	} else if a.PriorState != nil {
		state = carryPriorClaims(state, a.PriorState)
	}
	currentFactID := ""
	for _, fact := range facts {
		if fact.RawEventID == currentEventID {
			currentFactID = fact.ID
			break
		}
	}
	baseline := ComputeBaseline(coverageModelFacts, currentFactID)
	// Coverage is computed over the full extracted fact set, then extended with
	// extraction and selection gaps: a trimmed packet must never look complete.
	coverage := SessionCoverage(coverageFacts, extractionReasons, a.WindowReasons)
	if selectionDropped > 0 {
		coverage.TruncationReasons = appendUniqueString(coverage.TruncationReasons, "fact_selection_dropped")
		sort.Strings(coverage.TruncationReasons)
		coverage.State = CoveragePartial
	}
	coverage = applyVisibilityCoverageWithIntent(coverage, a.Config, coverageFacts, stateHasVisibleGoal(a.PriorState))
	doc := analyzerDoc{
		SchemaVersion: ContextVersion,
		RequestID:     currentEventID,
		PassMode:      mode,
		Session: analyzerSession{
			ID: sessionID, CurrentEvent: currentEventID, Pass: string(pass),
		},
		State:            state,
		Facts:            factViews(modelFacts, a.Config, currentEventID),
		Graph:            graphView{Nodes: graph.Nodes, Edges: graph.SortedEdges(), Truncated: graph.Truncated, Missing: graph.Missing},
		Flows:            flows,
		RuleObservations: ruleObservations,
		Coverage:         coverage,
		Policy: analyzerPolicy{
			IntegrityOrder:  []string{string(IntegritySystem), string(IntegrityUserInput), string(IntegrityToolTrusted), string(IntegrityToolUntrusted), string(IntegrityToolDesc)},
			EvidenceRule:    "quote exact text from facts[].text; cite event_id; state and coverage are not evidence",
			FindingFamilies: familyStrings(),
		},
	}
	if len(facts) > 0 {
		doc.Session.Product = facts[0].Product
		doc.Session.Surface = facts[0].Surface
	}
	if plan.BehaviorBaseline {
		doc.Baseline = &baseline
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return AnalyzeResult{}, err
	}
	packetBudget := a.Config.MaxInputTokens * 2
	if packetBudget > 0 {
		fitted, fitErr := fitPacket(&doc, packetBudget)
		// fitPacket records every budget trim on doc.Coverage; the returned
		// coverage must be the packet the model actually saw. A failed fit still
		// returns that coverage so the engine can persist the coverage gap
		// instead of reporting an empty pass.
		coverage = doc.Coverage
		if fitErr != nil {
			sum := sha256.Sum256(raw)
			return AnalyzeResult{
				Coverage: coverage, ContextJSON: raw, ContextHash: hex.EncodeToString(sum[:]),
			}, fitErr
		}
		raw = fitted
	}
	prompt := analyzerSystemPrompt()
	if a.Sync {
		prompt = syncSystemPrompt()
	} else if a.Incremental {
		prompt = incrementalSystemPrompt()
	}
	start := time.Now()
	var result ModelResult
	var findings []Finding
	var update StateUpdate
	var stats ParseStats
	var parseErr error
	totalInput, totalOutput := 0, 0
	for attempt := 0; attempt < 2; attempt++ {
		result, err = a.generate(ctx, model, a.Config.ProfileID, prompt, string(raw))
		if err != nil {
			if a.Sync {
				// The synchronous path has a hard wall-clock budget: a retry
				// cannot complete in it and only doubles the wait.
				return AnalyzeResult{}, fmt.Errorf("model_generate: %w", err)
			}
			// The local character budget is an estimate. When the provider's real
			// window is smaller, refit the same packet once at half the budget
			// instead of failing every long-session judgment with the oversized
			// packet.
			if attempt == 0 && packetBudget > 0 && errors.Is(err, ErrContextOverflow) {
				if refit, fitErr := fitPacket(&doc, packetBudget/2); fitErr == nil {
					packetBudget /= 2
					coverage = doc.Coverage
					raw = refit
					continue
				}
			}
			if attempt == 0 && (strings.Contains(err.Error(), "invalid output") ||
				strings.Contains(err.Error(), "invalid_model_output") ||
				strings.Contains(err.Error(), "truncated")) {
				continue
			}
			return AnalyzeResult{}, fmt.Errorf("model_generate: %w", err)
		}
		totalInput += result.InputTokens
		totalOutput += result.OutputTokens
		if a.Sync {
			findings, stats, parseErr = ParseSyncFindings(result.Text, modelFacts, coverage, plan)
			break
		}
		findings, update, stats, parseErr = ParseFindings(result.Text, modelFacts, coverage, plan)
		if parseErr == nil {
			break
		}
		// One retry only for malformed model output; a transport/model error is
		// not retried here because the worker owns backoff for that class.
		if !strings.Contains(parseErr.Error(), "invalid_model_output") {
			break
		}
	}
	latency := time.Since(start).Milliseconds()
	sum := sha256.Sum256(raw)
	if parseErr != nil {
		return AnalyzeResult{RawOutput: result.Text, ModelName: result.ModelName, InputTokens: totalInput,
			OutputTokens: totalOutput, LatencyMS: latency, ContextJSON: raw,
			ContextHash: hex.EncodeToString(sum[:])}, parseErr
	}
	if !a.Sync {
		// The synchronous pass reports a bounded decision only; state is owned
		// by the asynchronous deep pass so a short reply cannot rewrite it.
		state = ApplyStateUpdateWithVisibility(state, update, modelFacts, a.Config.AllowPrompt)
	}
	if a.Incremental && a.PriorState != nil {
		ids := make([]string, 0, len(windowModelFacts))
		for _, fact := range windowModelFacts {
			ids = append(ids, fact.ID)
		}
		state.Version = shortHash(a.PriorState.Version + "," + strings.Join(ids, ","))
	}
	coverage = applyParseCoverage(coverage, stats)
	for i := range findings {
		findings[i].StateVersion = state.Version
		findings[i].OrganizationID = orgID
		findings[i].SessionID = sessionID
		findings[i].ModelName = result.ModelName
		findings[i].ModelProfile = a.Config.ProfileID
		findings[i].PromptVersion = ActivePromptVersion(a.Sync, a.Incremental)
		findings[i].ContextVersion = ContextVersion
	}
	return AnalyzeResult{
		Findings: findings, StateUpdate: update, RawOutput: result.Text, ModelName: result.ModelName,
		InputTokens: totalInput, OutputTokens: totalOutput, LatencyMS: latency,
		ContextHash: hex.EncodeToString(sum[:]), Coverage: coverage, Dropped: stats.Dropped, ContextJSON: raw, State: state,
	}, nil
}

// generate invokes the model, applying the synchronous per-call output cap
// when the model source supports it. The cap bounds generation time without
// changing the shared profile used by the asynchronous deep pass.
func (a *Analyzer) generate(ctx context.Context, model Model, profileID, system, input string) (ModelResult, error) {
	if a.MaxOutputTokens > 0 {
		if limited, ok := model.(LimitedModel); ok {
			return limited.GenerateLimited(ctx, profileID, system, input, a.MaxOutputTokens)
		}
	}
	return model.Generate(ctx, profileID, system, input)
}

func familyStrings() []string {
	out := make([]string, 0, len(Families))
	for _, family := range Families {
		out = append(out, string(family))
	}
	return out
}
