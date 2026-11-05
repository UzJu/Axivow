package detection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// Analyze runs one semantic pass.
func (a *Analyzer) Analyze(ctx context.Context, orgID, sessionID, currentEventID string, pass Pass, allFacts []Fact, plan Plan) (AnalyzeResult, error) {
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
	facts := selectFacts(allFacts, currentEventID, plan.MaxFactsFor(pass))
	graph := BuildGraph(sessionID, facts, DefaultMaxGraphNodes, DefaultMaxGraphEdges).SliceFor(currentEventID, DefaultMaxGraphNodes, DefaultMaxGraphEdges)
	flowOpts := DefaultFlowOptions()
	flowOpts.EnableSemantic = plan.SemanticTaint
	flowOpts.EnableCounterfactual = plan.Counterfactual
	flowOpts.Embedder = a.Embedder
	flows := ComputeFlowsContext(ctx, facts, flowOpts)
	state := DeriveState(sessionID, allFacts, flows)
	currentFactID := ""
	for _, fact := range facts {
		if fact.RawEventID == currentEventID {
			currentFactID = fact.ID
			break
		}
	}
	baseline := ComputeBaseline(allFacts, currentFactID)
	coverage := SessionCoverage(facts, nil, nil)
	coverage = applyVisibilityCoverage(coverage, a.Config, facts)
	doc := analyzerDoc{
		SchemaVersion: ContextVersion,
		RequestID:     currentEventID,
		Session: analyzerSession{
			ID: sessionID, CurrentEvent: currentEventID, Pass: string(pass),
		},
		State:    state,
		Facts:    factViews(facts, a.Config, currentEventID),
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
	}
	start := time.Now()
	var result ModelResult
	var findings []Finding
	var update StateUpdate
	var dropped int
	var parseErr error
	totalInput, totalOutput := 0, 0
	for attempt := 0; attempt < 2; attempt++ {
		result, err = model.Generate(ctx, a.Config.ProfileID, analyzerSystemPrompt(), string(raw))
		if err != nil {
			if attempt == 0 && (strings.Contains(err.Error(), "invalid output") || strings.Contains(err.Error(), "truncated")) {
				continue
			}
			return AnalyzeResult{}, fmt.Errorf("model_generate: %w", err)
		}
		totalInput += result.InputTokens
		totalOutput += result.OutputTokens
		findings, update, dropped, parseErr = ParseFindings(result.Text, facts, coverage, plan)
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
	state = ApplyStateUpdate(state, update, facts)
	for i := range findings {
		findings[i].StateVersion = state.Version
		findings[i].OrganizationID = orgID
		findings[i].SessionID = sessionID
		findings[i].ModelName = result.ModelName
		findings[i].ModelProfile = a.Config.ProfileID
		findings[i].PromptVersion = PromptVersion
		findings[i].ContextVersion = ContextVersion
	}
	return AnalyzeResult{
		Findings: findings, StateUpdate: update, RawOutput: result.Text, ModelName: result.ModelName,
		InputTokens: totalInput, OutputTokens: totalOutput, LatencyMS: latency,
		ContextHash: hex.EncodeToString(sum[:]), Coverage: coverage, Dropped: dropped, ContextJSON: raw, State: state,
	}, nil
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

// ParseFindings validates the model's family-scoped output against the exact
// fact text. Invalid evidence is dropped; a malicious finding with no valid
// evidence is downgraded to undetermined rather than trusted.
func ParseFindings(raw string, facts []Fact, coverage Coverage, plan Plan) ([]Finding, StateUpdate, int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, StateUpdate{}, 0, errors.New("empty_model_output")
	}
	if start := strings.Index(raw, "{"); start >= 0 {
		if end := strings.LastIndex(raw, "}"); end > start {
			raw = raw[start : end+1]
		}
	}
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	// Models sometimes add an explanatory field such as "note". Unknown
	// top-level fields are ignored; evidence and verdict validation below stay
	// strict.
	var output parsedOutput
	if err := decoder.Decode(&output); err != nil {
		return nil, StateUpdate{}, 0, fmt.Errorf("invalid_model_output: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, StateUpdate{}, 0, errors.New("invalid_model_output: trailing data")
	}
	if len(output.Findings) > 16 {
		return nil, StateUpdate{}, 0, errors.New("too_many_findings")
	}
	textByEvent, integrityByEvent := eventTexts(facts)
	now := time.Now().UTC()
	var findings []Finding
	dropped := 0
	for _, item := range output.Findings {
		if !ValidFamily(string(item.Family)) {
			dropped++
			continue
		}
		switch item.Verdict {
		case VerdictBenign, VerdictSuspicious, VerdictMalicious, VerdictUndetermined:
		default:
			dropped++
			continue
		}
		if item.Confidence < 0 || item.Confidence > 1 || item.RiskScore < 0 || item.RiskScore > 100 {
			dropped++
			continue
		}
		evidence := make([]FindingEvidence, 0, len(item.Evidence))
		for _, candidate := range item.Evidence {
			candidate.EventID = strings.TrimSpace(candidate.EventID)
			candidate.Quote = strings.TrimSpace(candidate.Quote)
			if candidate.EventID == "" || candidate.Quote == "" || len([]rune(candidate.Quote)) > 2000 {
				continue
			}
			text, ok := textByEvent[candidate.EventID]
			if !ok || !strings.Contains(text, candidate.Quote) {
				continue
			}
			candidate.Integrity = integrityByEvent[candidate.EventID]
			evidence = append(evidence, candidate)
			if len(evidence) >= 8 {
				break
			}
		}
		verdict := item.Verdict
		if verdict == VerdictMalicious && len(evidence) == 0 {
			verdict = VerdictUndetermined
			dropped++
		}
		// Low-risk observations are not findings. They remain visible through
		// coverage and flow signals, but must not create alert noise.
		if (verdict == VerdictUndetermined || verdict == VerdictBenign) && item.RiskScore < 40 {
			dropped++
			continue
		}
		if verdict == VerdictSuspicious && item.RiskScore < 40 {
			dropped++
			continue
		}
		name := scrubText(item.DetectionName, 40)
		if name == "" {
			name = FamilyLabel(item.Family)
		}
		missing := make([]string, 0, len(item.MissingContext))
		for _, field := range item.MissingContext {
			if field = strings.TrimSpace(field); field != "" && len(missing) < 12 {
				missing = appendUniqueString(missing, scrubText(field, 80))
			}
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
		if plan.MinConfidence > 0 && finding.Confidence < plan.MinConfidence && finding.Verdict == VerdictMalicious {
			finding.Verdict = VerdictSuspicious
			finding.Status = StatusNeedsReview
		}
		if err := ValidateFinding(finding); err != nil {
			dropped++
			continue
		}
		findings = append(findings, finding)
	}
	if len(findings) > plan.MaxFindings && plan.MaxFindings > 0 {
		sort.Slice(findings, func(i, j int) bool {
			if findings[i].RiskScore != findings[j].RiskScore {
				return findings[i].RiskScore > findings[j].RiskScore
			}
			return findings[i].Family < findings[j].Family
		})
		findings = findings[:plan.MaxFindings]
	}
	return findings, output.StateUpdate, dropped, nil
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
