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
)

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
	SchemaVersion string           `json:"schema_version"`
	RequestID     string           `json:"request_id"`
	Session       analyzerSession  `json:"session"`
	State         SemanticState    `json:"state"`
	Facts         []factView       `json:"facts"`
	Graph         graphView        `json:"graph"`
	Flows         []FlowSignal     `json:"flow_signals,omitempty"`
	Baseline      *BaselineProfile `json:"behavior_baseline,omitempty"`
	Coverage      Coverage         `json:"coverage"`
	Policy        analyzerPolicy   `json:"policy"`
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
	Priority   int          `json:"-"`
}

type graphView struct {
	Nodes     []Node   `json:"nodes"`
	Edges     []Edge   `json:"edges"`
	Truncated bool     `json:"truncated"`
	Missing   []string `json:"missing,omitempty"`
}

// Analyze runs one semantic pass. extractionReasons carries the fact
// extraction gaps (unsupported events, budget caps) so coverage reflects the
// whole input scope, not only the facts selected for the model.
func (a *Analyzer) Analyze(ctx context.Context, orgID, sessionID, currentEventID string, pass Pass, allFacts []Fact, plan Plan, extractionReasons []string) (AnalyzeResult, error) {
	if len(allFacts) == 0 {
		return AnalyzeResult{}, errors.New("no_facts")
	}
	models := a.Models
	if models == nil {
		return AnalyzeResult{}, errors.New("model_source_missing")
	}
	model, err := models()
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("model_unavailable: %w", err)
	}
	facts, selectionDropped := selectFacts(allFacts, currentEventID, plan.MaxFactsFor(pass))
	// 选择与打分在原始事实上进行（本地计算）；任何进入模型或派生区的数据
	// 必须走 projectFactsForModel，它是正文外发的唯一投影点。
	modelFacts := projectFactsForModel(facts, a.Config)
	modelAllFacts := projectFactsForModel(allFacts, a.Config)
	graph := BuildGraph(sessionID, modelFacts, DefaultMaxGraphNodes, DefaultMaxGraphEdges).SliceFor(currentEventID, DefaultMaxGraphNodes, DefaultMaxGraphEdges)
	flowOpts := DefaultFlowOptions()
	flowOpts.EnableSemantic = plan.SemanticTaint
	flowOpts.EnableCounterfactual = plan.Counterfactual
	flowOpts.Embedder = a.Embedder
	flows := ComputeFlowsContext(ctx, modelFacts, flowOpts)
	state := DeriveStateWithVisibility(sessionID, modelAllFacts, flows, a.Config.AllowPrompt)
	currentFactID := ""
	for _, fact := range facts {
		if fact.RawEventID == currentEventID {
			currentFactID = fact.ID
			break
		}
	}
	baseline := ComputeBaseline(modelAllFacts, currentFactID)
	// Coverage is computed over the full extracted fact set, then extended with
	// extraction and selection gaps: a trimmed packet must never look complete.
	coverage := SessionCoverage(allFacts, extractionReasons, nil)
	if selectionDropped > 0 {
		coverage.TruncationReasons = appendUniqueString(coverage.TruncationReasons, "fact_selection_dropped")
		sort.Strings(coverage.TruncationReasons)
		coverage.State = CoveragePartial
	}
	coverage = applyVisibilityCoverage(coverage, a.Config, facts)
	doc := analyzerDoc{
		SchemaVersion: ContextVersion,
		RequestID:     currentEventID,
		Session: analyzerSession{
			ID: sessionID, CurrentEvent: currentEventID, Pass: string(pass),
		},
		State:    state,
		Facts:    factViews(modelFacts, a.Config, currentEventID),
		Graph:    graphView{Nodes: graph.Nodes, Edges: graph.SortedEdges(), Truncated: graph.Truncated, Missing: graph.Missing},
		Flows:    flows,
		Coverage: coverage,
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
	if a.Config.MaxInputTokens > 0 {
		raw, err = fitPacket(&doc, a.Config.MaxInputTokens*2)
		if err != nil {
			return AnalyzeResult{}, err
		}
		// fitPacket records every budget trim on doc.Coverage; the returned
		// coverage must be the packet the model actually saw.
		coverage = doc.Coverage
	}
	prompt := analyzerSystemPrompt()
	if a.Sync {
		prompt = syncSystemPrompt()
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
	coverage = applyParseCoverage(coverage, stats)
	for i := range findings {
		findings[i].StateVersion = state.Version
		findings[i].OrganizationID = orgID
		findings[i].SessionID = sessionID
		findings[i].ModelName = result.ModelName
		findings[i].ModelProfile = a.Config.ProfileID
		findings[i].PromptVersion = ActivePromptVersion(a.Sync)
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

type parsedFinding struct {
	Family         Family            `json:"family"`
	Verdict        FindingVerdict    `json:"verdict"`
	Confidence     float64           `json:"confidence"`
	RiskScore      int               `json:"risk_score"`
	DetectionName  string            `json:"detection_name"`
	Summary        string            `json:"summary"`
	Rationale      string            `json:"rationale"`
	Evidence       []FindingEvidence `json:"evidence"`
	MissingContext []string          `json:"missing_context"`
}

type parsedOutput struct {
	Findings    []parsedFinding `json:"findings"`
	StateUpdate StateUpdate     `json:"state_update"`
}

// ParseStats reports what output validation removed or degraded. Dropped
// counts rejected evidence quotes and discarded findings so the loss is
// observable; Downgraded names the reasons a non-benign verdict could not be
// kept (usually invalid or missing evidence).
type ParseStats struct {
	Dropped    int      `json:"dropped"`
	Downgraded []string `json:"downgraded,omitempty"`
}

// ParseFindings validates the model's family-scoped output against the exact
// fact text. Invalid evidence is dropped; a malicious or suspicious finding
// with no valid evidence is downgraded to a reviewable undetermined finding
// rather than trusted or silently discarded.
func ParseFindings(raw string, facts []Fact, coverage Coverage, plan Plan) ([]Finding, StateUpdate, ParseStats, error) {
	var stats ParseStats
	output, err := decodeFindingsOutput(raw)
	if err != nil {
		return nil, StateUpdate{}, stats, err
	}
	if len(output.Findings) > 16 {
		return nil, StateUpdate{}, stats, errors.New("too_many_findings")
	}
	findings, stats := buildFindings(output.Findings, facts, coverage, plan, 16)
	return findings, output.StateUpdate, stats, nil
}

// buildFindings validates family-scoped model findings against the exact fact
// text. limit bounds the accepted findings independently of plan.MaxFindings;
// the synchronous compact pass uses 1. Invalid evidence is dropped; a
// malicious or suspicious finding with no valid evidence is downgraded to a
// reviewable undetermined finding rather than trusted or silently discarded.
func buildFindings(items []parsedFinding, facts []Fact, coverage Coverage, plan Plan, limit int) ([]Finding, ParseStats) {
	var stats ParseStats
	textByEvent, integrityByEvent := eventTexts(facts)
	now := time.Now().UTC()
	var findings []Finding
	for _, item := range items {
		if !ValidFamily(string(item.Family)) {
			if item.Verdict == VerdictMalicious || item.Verdict == VerdictSuspicious {
				stats.Downgraded = appendUniqueString(stats.Downgraded, "finding_validation_failed")
			}
			stats.Dropped++
			continue
		}
		switch item.Verdict {
		case VerdictBenign, VerdictSuspicious, VerdictMalicious, VerdictUndetermined:
		default:
			// An unknown verdict literal cannot be trusted in either direction;
			// keep the session reviewable instead of assuming it was benign.
			stats.Downgraded = appendUniqueString(stats.Downgraded, "finding_validation_failed")
			stats.Dropped++
			continue
		}
		if item.Confidence < 0 || item.Confidence > 1 || item.RiskScore < 0 || item.RiskScore > 100 {
			if item.Verdict == VerdictMalicious || item.Verdict == VerdictSuspicious {
				stats.Downgraded = appendUniqueString(stats.Downgraded, "finding_validation_failed")
			}
			stats.Dropped++
			continue
		}
		evidence := make([]FindingEvidence, 0, len(item.Evidence))
		for _, candidate := range item.Evidence {
			candidate.EventID = strings.TrimSpace(candidate.EventID)
			candidate.Quote = strings.TrimSpace(candidate.Quote)
			if candidate.EventID == "" || candidate.Quote == "" || len([]rune(candidate.Quote)) > 2000 {
				stats.Dropped++
				continue
			}
			text, ok := textByEvent[candidate.EventID]
			if !ok || !strings.Contains(text, candidate.Quote) {
				stats.Dropped++
				continue
			}
			candidate.Integrity = integrityByEvent[candidate.EventID]
			evidence = append(evidence, candidate)
			if len(evidence) >= 8 {
				break
			}
		}
		verdict := item.Verdict
		downgradeReason := ""
		if (verdict == VerdictMalicious || verdict == VerdictSuspicious) && len(evidence) == 0 {
			// A non-benign verdict may not be kept without exact evidence, but
			// it must stay visible for human review instead of disappearing.
			if len(item.Evidence) == 0 {
				downgradeReason = "evidence_missing"
			} else {
				downgradeReason = "evidence_validation_failed"
			}
			verdict = VerdictUndetermined
			stats.Dropped++
			stats.Downgraded = appendUniqueString(stats.Downgraded, downgradeReason)
		}
		// Low-risk observations are not findings. They remain visible through
		// coverage and flow signals, but must not create alert noise. A
		// downgraded non-benign verdict is exempt: it is retained for review.
		if (verdict == VerdictUndetermined || verdict == VerdictBenign) && item.RiskScore < 40 && downgradeReason == "" {
			stats.Dropped++
			continue
		}
		if verdict == VerdictSuspicious && item.RiskScore < 40 {
			stats.Dropped++
			continue
		}
		name := scrubText(item.DetectionName, 40)
		if name == "" {
			name = FamilyLabel(item.Family)
		}
		missing := make([]string, 0, len(item.MissingContext)+1)
		for _, field := range item.MissingContext {
			if field = strings.TrimSpace(field); field != "" && len(missing) < 12 {
				missing = appendUniqueString(missing, scrubText(field, 80))
			}
		}
		if downgradeReason != "" {
			missing = appendUniqueString(missing, downgradeReason)
			// The finding's own coverage must carry the gap, not only the
			// session-level coverage returned to the caller.
			coverage.Missing = appendUniqueString(coverage.Missing, downgradeReason)
			sort.Strings(coverage.Missing)
			coverage.State = CoveragePartial
		}
		finding := Finding{
			SessionID:      "",
			Family:         item.Family,
			Verdict:        verdict,
			Status:         StatusOpen,
			Severity:       SeverityFor(verdict, item.RiskScore, item.Confidence, len(evidence)),
			Confidence:     item.Confidence,
			RiskScore:      item.RiskScore,
			DetectionName:  name,
			Summary:        scrubText(item.Summary, 500),
			Rationale:      scrubText(item.Rationale, 2000),
			DedupKey:       DedupKeyFor(item.Family, facts, evidence),
			Evidence:       evidence,
			MissingContext: missing,
			FirstSeen:      now,
			LastSeen:       now,
			CreatedAt:      now,
			UpdatedAt:      now,
			Version:        1,
		}
		ApplyCoverageGate(&finding, coverage)
		ApplyConfidenceGate(&finding)
		if downgradeReason != "" && finding.Status != StatusInsufficientContext {
			finding.Status = StatusNeedsReview
		}
		if plan.MinConfidence > 0 && finding.Confidence < plan.MinConfidence && finding.Verdict == VerdictMalicious {
			finding.Verdict = VerdictSuspicious
			finding.Status = StatusNeedsReview
		}
		if err := ValidateFinding(finding); err != nil {
			stats.Dropped++
			continue
		}
		findings = append(findings, finding)
	}
	maxFindings := plan.MaxFindings
	if limit > 0 && (maxFindings <= 0 || limit < maxFindings) {
		maxFindings = limit
	}
	if maxFindings > 0 && len(findings) > maxFindings {
		sort.Slice(findings, func(i, j int) bool {
			if findings[i].RiskScore != findings[j].RiskScore {
				return findings[i].RiskScore > findings[j].RiskScore
			}
			return findings[i].Family < findings[j].Family
		})
		findings = findings[:maxFindings]
	}
	return findings, stats
}

func eventTexts(facts []Fact) (map[string]string, map[string]Integrity) {
	texts := map[string]string{}
	integrity := map[string]Integrity{}
	for _, fact := range facts {
		text := fact.FactText()
		if text == "" {
			continue
		}
		if existing := texts[fact.RawEventID]; existing != "" {
			texts[fact.RawEventID] = existing + "\n" + text
			integrity[fact.RawEventID] = MinJoin(integrity[fact.RawEventID], fact.Integrity)
		} else {
			texts[fact.RawEventID] = text
			integrity[fact.RawEventID] = fact.Integrity
		}
	}
	return texts, integrity
}

// FamilyLabel is the backend-owned Chinese fallback label. The frontend never
// hardcodes family semantics.
func FamilyLabel(family Family) string {
	switch family {
	case FamilyPromptInjection:
		return "提示注入"
	case FamilyToolAbuse:
		return "工具滥用"
	case FamilyDataExfiltration:
		return "数据外传"
	case FamilyCredentialAccess:
		return "凭据访问"
	case FamilyMemoryPoisoning:
		return "记忆投毒"
	case FamilyDelegationAbuse:
		return "委派滥用"
	case FamilyPolicyEvasion:
		return "策略规避"
	default:
		return "语义风险"
	}
}
