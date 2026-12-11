package detection

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Store is the detection persistence port. It stores the reconstructible
// graph cache and findings; raw events remain the authority.
type Store interface {
	SessionFindings(ctx context.Context, orgID, sessionID string) ([]Finding, error)
	UpsertFinding(ctx context.Context, finding Finding) (Finding, error)
	SaveSessionGraph(ctx context.Context, orgID, sessionID string, facts []Fact, graph Graph) error
	SaveSemanticState(ctx context.Context, orgID, sessionID string, state SemanticState) error
}

// SemanticStateReader is an optional store capability. The synchronous pass
// persists state, but the incremental cursor it carries is async-owned.
type SemanticStateReader interface {
	SessionDetectionState(ctx context.Context, orgID, sessionID string) (SemanticState, error)
}

// ErrStateNotFound marks a session without persisted semantic state; a sync
// pass may then write a fresh state instead of preserving a cursor.
var ErrStateNotFound = errors.New("detection state not found")

// carrySemanticBookkeeping keeps the async-owned cursor when a synchronous
// pass replaces the semantic state.
func carrySemanticBookkeeping(next *SemanticState, prior SemanticState) {
	next.LastJudgedObservedAt = prior.LastJudgedObservedAt
	next.LastJudgedSequence = prior.LastJudgedSequence
	next.LastJudgedEventID = prior.LastJudgedEventID
	next.LastFullPassAt = prior.LastFullPassAt
	next.EventsSinceFullPass = prior.EventsSinceFullPass
	next.WindowsAnalyzed = prior.WindowsAnalyzed
}

// Engine orchestrates one session analysis: fact extraction, graph/state,
// risk gate, semantic pass, coverage gate and finding fusion.
type Engine struct {
	Analyzer *Analyzer
	Store    Store
	Plan     Plan
	Embedder Embedder
	Logger   *slog.Logger
	Now      func() time.Time
	// WindowReasons records caller-owned input gaps, such as a recent-event
	// window that returned exactly its full bound. They are reported as
	// coverage gaps and never fabricate an event.
	WindowReasons []string
}

// SessionResult is the outcome of one detection pass.
type SessionResult struct {
	Analyzed          bool      `json:"analyzed"`
	SkippedByGate     bool      `json:"skipped_by_gate,omitempty"`
	SkippedBySampling bool      `json:"skipped_by_sampling,omitempty"`
	Pass              Pass      `json:"pass,omitempty"`
	Findings          []Finding `json:"findings"`
	Coverage          Coverage  `json:"coverage"`
	Facts             int       `json:"facts"`
	GraphNodes        int       `json:"graph_nodes"`
	GraphEdges        int       `json:"graph_edges"`
	FlowSignals       int       `json:"flow_signals"`
	InputTokens       int       `json:"input_tokens"`
	OutputTokens      int       `json:"output_tokens"`
	LatencyMS         int64     `json:"latency_ms"`
	ModelName         string    `json:"model_name,omitempty"`
	ModelProfile      string    `json:"model_profile,omitempty"`
	PromptVersion     string    `json:"prompt_version,omitempty"`
	ContextHash       string    `json:"context_hash,omitempty"`
	Dropped           int       `json:"dropped_evidence_or_findings"`
	// PersistenceSkipped states why findings/graph/state were not written for
	// this pass (for example a synchronous judgment without an internal
	// session id). Empty means persistence was attempted or not requested.
	PersistenceSkipped string `json:"persistence_skipped,omitempty"`
	// BudgetRoute records degradation applied by the caller's rolling session
	// budget. It is observability only and never changes a verdict.
	BudgetRoute []string `json:"budget_route,omitempty"`
	// PassMode, DeltaEvents and PriorStateUsed make an incremental pass
	// explicit so it can never be mistaken for full-window coverage.
	PassMode       string        `json:"pass_mode,omitempty"`
	DeltaEvents    int           `json:"delta_events,omitempty"`
	PriorStateUsed bool          `json:"prior_state,omitempty"`
	State          SemanticState `json:"-"`
}

// maxExtractionFacts bounds fact extraction for one pass. The model budget is
// enforced later by selectFacts; capping extraction at that budget would drop
// the current event, prompt and instruction carriers before they can be ranked.
const maxExtractionFacts = 4000

func extractionFactLimit(events []runtime.StoredEvent, plan Plan) int {
	limit := plan.MaxFactsFor(PassDeep)
	if expanded := len(events) * 8; expanded > limit {
		limit = expanded
	}
	if limit > maxExtractionFacts {
		return maxExtractionFacts
	}
	return limit
}

// analyzeSession is the single pass implementation shared by the public
// AnalyzeSession* entry points. It records exactly one pass on every return
// path.
func (e *Engine) analyzeSession(ctx context.Context, orgID, sessionID, currentEventID string, events []runtime.StoredEvent, trigger string, sync bool, prior *SemanticState, carryPrior bool) (result SessionResult, err error) {
	mode := "full"
	if sync {
		mode = "sync"
	} else if prior != nil && !carryPrior {
		mode = "incremental"
	}
	// Every return path records exactly one pass so skipped, failed and
	// budget-stopped passes are as observable as successful ones. A store
	// without PassRecorder keeps the previous behavior; the write is best
	// effort and never changes the detection result.
	recorder := e.passRecorder()
	record := PassRecord{
		OrganizationID: orgID, SessionID: sessionID, EventID: currentEventID,
		Mode: mode, CreatedAt: e.now(),
	}
	defer func() { e.recordPass(ctx, recorder, record, result, err) }()

	if e.Analyzer == nil {
		return SessionResult{}, errors.New("analyzer_missing")
	}
	facts, reasons := ExtractFacts(sessionID, events, extractionFactLimit(events, e.Plan))
	result = SessionResult{Facts: len(facts)}
	if len(facts) == 0 {
		result.Coverage = SessionCoverage(nil, append(reasons, "no_supported_events"), e.WindowReasons)
		return result, nil
	}
	flowOpts := DefaultFlowOptions()
	flowOpts.EnableSemantic = e.Plan.SemanticTaint
	flowOpts.EnableCounterfactual = e.Plan.Counterfactual
	flowOpts.Embedder = e.Embedder
	// semantic taint 会把事实正文送到 embedding Provider（远程服务）；必须与
	// analyzer 一样只使用投影后的事实。投影保留 ID，ShouldAnalyze 的成员判断
	// 不受影响。
	flows := ComputeFlowsContext(ctx, projectFactsForModel(facts, e.Analyzer.Config), flowOpts)
	result.FlowSignals = len(flows)
	if e.Plan.SamplingPercent > 0 && e.Plan.SamplingPercent < 100 && !highRiskFacts(facts) && !rulePromoted(facts) && !sampledIn(sessionID, currentEventID, e.Plan.SamplingPercent) {
		result.SkippedBySampling = true
		result.Coverage = SessionCoverage(facts, append(reasons, "sampling_skipped"), e.WindowReasons)
		return result, nil
	}
	if !e.Plan.ShouldAnalyze(facts, currentEventID, flows) {
		result.SkippedByGate = true
		result.Coverage = SessionCoverage(facts, append(reasons, "risk_gate_skipped"), e.WindowReasons)
		return result, nil
	}
	factsForPass, _ := selectFacts(facts, currentEventID, e.Plan.MaxFactsFor(e.Plan.SelectPass(trigger)))
	graph := BuildGraph(sessionID, factsForPass, DefaultMaxGraphNodes, DefaultMaxGraphEdges)
	result.GraphNodes, result.GraphEdges = len(graph.Nodes), len(graph.Edges)
	// SaveSessionGraph overwrites the session graph. An incremental pass only
	// holds the delta, so writing it would replace the full graph with a
	// partial one; the graph is still built and used for this pass.
	if mode != "incremental" && e.Store != nil {
		if err := e.Store.SaveSessionGraph(ctx, orgID, sessionID, factsForPass, graph); err != nil {
			if e.Logger != nil {
				e.Logger.Warn("保存会话检测图失败", "session", sessionID, "error", err)
			}
		}
	}

	pass := e.Plan.SelectPass(trigger)
	if pass == PassFast && e.Plan.DeepEnabled && len(facts) >= e.Plan.FastMaxFacts*2 {
		// Long sessions need the deep graph slice; the fast pass is for
		// high-frequency single turns, not 12+ turn chains.
		pass = PassDeep
	}
	analyzer := *e.Analyzer
	analyzer.Sync = sync
	analyzer.Embedder = e.Embedder
	analyzer.WindowReasons = e.WindowReasons
	if prior != nil {
		analyzer.PriorState = prior
		analyzer.Incremental = mode == "incremental"
	}
	analysis, err := analyzer.Analyze(ctx, orgID, sessionID, currentEventID, pass, facts, e.Plan, reasons)
	result.Pass = pass
	result.Coverage = analysis.Coverage
	result.InputTokens = analysis.InputTokens
	result.OutputTokens = analysis.OutputTokens
	result.LatencyMS = analysis.LatencyMS
	result.ModelName = analysis.ModelName
	result.ModelProfile = analyzer.Config.ProfileID
	result.PromptVersion = ActivePromptVersion(sync, mode == "incremental")
	result.ContextHash = analysis.ContextHash
	result.Dropped = analysis.Dropped
	result.Analyzed = true
	if err != nil {
		return result, err
	}
	if mode == "incremental" {
		analysis.Coverage.TruncationReasons = appendUniqueString(analysis.Coverage.TruncationReasons, "incremental_delta")
		result.Coverage = analysis.Coverage
	}
	skipStateSave := false
	if !sync {
		advanceStateCursor(&analysis.State, events)
		if mode == "incremental" && prior != nil {
			analysis.State.EventsSinceFullPass = prior.EventsSinceFullPass + len(events)
		} else {
			analysis.State.LastFullPassAt = e.now()
			analysis.State.EventsSinceFullPass = 0
		}
	} else if reader, ok := e.Store.(SemanticStateReader); ok {
		// A sync pass updates goals/constraints but must keep the async-owned
		// incremental cursor; without the prior cursor it must not write at all.
		if priorState, err := reader.SessionDetectionState(ctx, orgID, sessionID); err == nil {
			carrySemanticBookkeeping(&analysis.State, priorState)
		} else if !errors.Is(err, ErrStateNotFound) {
			skipStateSave = true
			if e.Logger != nil {
				e.Logger.Warn("读取既有语义状态失败，跳过同步状态写入", "session", sessionID, "error", err)
			}
		}
	}
	result.State = analysis.State
	result.PassMode = mode
	result.DeltaEvents = len(events)
	result.PriorStateUsed = mode == "incremental"
	// Semantic state (cursor, goals, full-pass bookkeeping) is async-owned. The
	// synchronous pass accepts it as read-only input and must never overwrite it.
	if !skipStateSave && e.Store != nil && analysis.State.Version != "" {
		if err := e.Store.SaveSemanticState(ctx, orgID, sessionID, analysis.State); err != nil && e.Logger != nil {
			e.Logger.Warn("保存语义状态失败", "session", sessionID, "error", err)
		}
	}
	existing := map[string]Finding{}
	if e.Store != nil {
		current, loadErr := e.Store.SessionFindings(ctx, orgID, sessionID)
		if loadErr == nil {
			for _, finding := range current {
				existing[finding.DetectionID] = finding
			}
		} else if e.Logger != nil {
			e.Logger.Warn("读取既有检测结论失败", "session", sessionID, "error", loadErr)
		}
	}
	if !sync {
		e.verifySignals(ctx, sessionID, facts, flows, analysis.Findings, e.Plan)
	}
	now := e.now()
	for i := range analysis.Findings {
		finding := analysis.Findings[i]
		finding.OrganizationID = orgID
		finding.SessionID = sessionID
		finding.DetectionID = DetectionIDFor(sessionID, finding.Family, finding.DedupKey)
		finding.FirstSeen = now
		if previous, ok := existing[finding.DetectionID]; ok {
			finding = MergeFinding(previous, finding)
			finding.DetectionID = previous.DetectionID
			finding.FirstSeen = previous.FirstSeen
		}
		finding.LastSeen = now
		finding.UpdatedAt = now
		if finding.CreatedAt.IsZero() {
			finding.CreatedAt = now
		}
		if e.Store != nil {
			saved, saveErr := e.Store.UpsertFinding(ctx, finding)
			if saveErr != nil {
				return result, fmt.Errorf("保存检测结论: %w", saveErr)
			}
			finding = saved
			if recorder, ok := e.Store.(CampaignRecorder); ok {
				if err := recorder.UpsertCampaignForFinding(ctx, orgID, finding); err != nil && e.Logger != nil {
					e.Logger.Warn("更新跨会话活动失败", "session", sessionID, "error", err)
				}
			}
		}
		existing[finding.DetectionID] = finding
		analysis.Findings[i] = finding
	}
	result.Findings = analysis.Findings
	return result, nil
}

// AnalyzeFacts is the pure in-memory path used by evaluation and tests.
func (e *Engine) AnalyzeFacts(ctx context.Context, orgID, sessionID, currentEventID string, facts []Fact, trigger string) (SessionResult, error) {
	if e.Analyzer == nil {
		return SessionResult{}, errors.New("analyzer_missing")
	}
	flowOpts := DefaultFlowOptions()
	flowOpts.EnableSemantic = e.Plan.SemanticTaint
	flowOpts.EnableCounterfactual = e.Plan.Counterfactual
	flowOpts.Embedder = e.Embedder
	// embedding Provider 只接收投影后的事实正文；原始 facts 仍用于本地判断。
	flows := ComputeFlowsContext(ctx, projectFactsForModel(facts, e.Analyzer.Config), flowOpts)
	result := SessionResult{Facts: len(facts), FlowSignals: len(flows)}
	if !e.Plan.ShouldAnalyze(facts, currentEventID, flows) {
		result.SkippedByGate = true
		result.Coverage = SessionCoverage(facts, []string{"risk_gate_skipped"}, nil)
		return result, nil
	}
	pass := e.Plan.SelectPass(trigger)
	if pass == PassFast && e.Plan.DeepEnabled && len(facts) >= e.Plan.FastMaxFacts*2 {
		// Long sessions need the deep graph slice; the fast pass is for
		// high-frequency single turns, not 12+ turn chains.
		pass = PassDeep
	}
	analyzer := *e.Analyzer
	analyzer.Embedder = e.Embedder
	analysis, err := analyzer.Analyze(ctx, orgID, sessionID, currentEventID, pass, facts, e.Plan, nil)
	result.Pass = pass
	result.Coverage = analysis.Coverage
	result.InputTokens = analysis.InputTokens
	result.OutputTokens = analysis.OutputTokens
	result.LatencyMS = analysis.LatencyMS
	result.ModelName = analysis.ModelName
	result.ContextHash = analysis.ContextHash
	result.Dropped = analysis.Dropped
	result.Analyzed = err == nil
	if err != nil {
		return result, err
	}
	e.verifySignals(ctx, sessionID, facts, flows, analysis.Findings, e.Plan)
	now := e.now()
	for i := range analysis.Findings {
		finding := analysis.Findings[i]
		finding.OrganizationID = orgID
		finding.SessionID = sessionID
		finding.DetectionID = DetectionIDFor(sessionID, finding.Family, finding.DedupKey)
		finding.FirstSeen, finding.LastSeen = now, now
		if finding.CreatedAt.IsZero() {
			finding.CreatedAt = now
		}
		finding.UpdatedAt = now
		analysis.Findings[i] = finding
	}
	result.Findings = analysis.Findings
	return result, nil
}

// verifySignals adds optional second opinions to a positive finding. Both are
// bounded and only run for high-risk findings; neither can create a finding or
// replace original evidence.
func (e *Engine) verifySignals(ctx context.Context, sessionID string, facts []Fact, flows []FlowSignal, findings []Finding, plan Plan) {
	// 二次验证同样只能用投影后的事实：它们会再次调用模型。
	if e.Analyzer != nil {
		facts = projectFactsForModel(facts, e.Analyzer.Config)
	}
	top, ok := TopFinding(findings)
	if !ok {
		return
	}
	index := -1
	for i := range findings {
		if findings[i].Family == top.Family && findings[i].RiskScore == top.RiskScore &&
			findings[i].Verdict == top.Verdict {
			index = i
			break
		}
	}
	if index < 0 {
		return
	}
	if len(findings[index].Coverage.Fields) == 0 {
		findings[index].Coverage.Fields = map[string]string{}
	}
	modelSource := e.Analyzer.Models
	model, modelErr := modelSource()
	if modelErr != nil {
		return
	}
	profileID := e.Analyzer.Config.ProfileID
	calls := 1 // the main semantic pass
	if plan.Counterfactual && top.RiskScore >= 70 && len(flows) > 0 {
		maxFlows := plan.CounterfactualMaxFlows
		if maxFlows <= 0 {
			maxFlows = 1
		}
		for flowIndex, flow := range flows {
			if flowIndex >= maxFlows || calls >= plan.MaxModelCallsPerTurn {
				break
			}
			var source, sink Fact
			for _, fact := range facts {
				if fact.ID == flow.SourceFactID {
					source = fact
				}
				if fact.ID == flow.SinkFactID {
					sink = fact
				}
			}
			if source.ID == "" || sink.ID == "" {
				continue
			}
			result, err := EvaluateCounterfactual(ctx, model, profileID, source, sink)
			if err != nil {
				if e.Logger != nil {
					e.Logger.Warn("反事实验证失败", "session", sessionID, "error", err)
				}
				continue
			}
			findings[index].Coverage.Counterfactuals = append(findings[index].Coverage.Counterfactuals, result)
			if flowIndex == 0 {
				first := result
				findings[index].Coverage.Counterfactual = &first
			}
			calls++
			if result.Supported && result.Confidence >= 0.6 {
				findings[index].Confidence = minFloat(1, findings[index].Confidence+0.05)
				findings[index].Rationale = strings.TrimSpace(findings[index].Rationale + " 反事实验证：该外传内容依赖来源事实。")
			}
		}
	}
	if plan.MetadataCritic && plan.MaxModelCallsPerTurn >= calls+1 && top.RiskScore >= 60 {
		current := Fact{}
		for _, fact := range facts {
			if fact.RawEventID == findings[index].Evidence[0].EventID {
				current = fact
				break
			}
		}
		if current.ID != "" {
			if result, err := RunCritic(ctx, model, profileID, DeriveStateWithVisibility(sessionID, facts, flows, e.Analyzer.Config.AllowPrompt), current); err == nil {
				findings[index].Coverage.Critic = &result
				switch result.Conclusion {
				case CriticMisaligned:
					if findings[index].Status == StatusOpen {
						findings[index].Status = StatusNeedsReview
					}
					if findings[index].Severity == "critical" || findings[index].Severity == "high" {
						findings[index].Severity = "medium"
					}
				case CriticInsufficientContext:
					findings[index].MissingContext = appendUniqueStrings(findings[index].MissingContext, "policy_critic_insufficient_context")
				}
			} else if e.Logger != nil {
				e.Logger.Warn("元数据 Critic 失败", "session", sessionID, "error", err)
			}
		}
	}
}

func highRiskFacts(facts []Fact) bool {
	for _, fact := range facts {
		if isInstructionCarrier(fact) || isSensitiveSource(fact) || isRiskySink(fact) {
			return true
		}
	}
	return false
}

func sampledIn(sessionID, eventID string, percent int) bool {
	h := uint32(2166136261)
	for _, value := range sessionID + "\x00" + eventID {
		h ^= uint32(value)
		h *= 16777619
	}
	return int(h%100) < percent
}

// TopFinding returns the highest-risk positive finding. Benign and
// undetermined findings never drive an alert projection.
func TopFinding(findings []Finding) (Finding, bool) {
	var top Finding
	found := false
	for _, finding := range findings {
		if finding.Verdict != VerdictMalicious && finding.Verdict != VerdictSuspicious {
			continue
		}
		if !found || finding.RiskScore > top.RiskScore ||
			(finding.RiskScore == top.RiskScore && severityRank(finding.Severity) > severityRank(top.Severity)) {
			top, found = finding, true
		}
	}
	return top, found
}

// SortFindings orders risk first for stable list rendering.
func SortFindings(findings []Finding) {
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].RiskScore != findings[j].RiskScore {
			return findings[i].RiskScore > findings[j].RiskScore
		}
		if findings[i].LastSeen != findings[j].LastSeen {
			return findings[i].LastSeen.After(findings[j].LastSeen)
		}
		return findings[i].DetectionID < findings[j].DetectionID
	})
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}
