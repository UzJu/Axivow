package judgment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const ContextVersion = "runtime-context-3"

// ContextOptions bounds what one judgment request may send to a model.
type ContextOptions struct {
	DataPolicy DataPolicy
	// Sources controls which content classes may be sent. Zero means derive
	// from DataPolicy for backwards-compatible callers.
	Sources        ContentSources
	MaxEvents      int
	MaxInputTokens int
	// RecentWindowEvents caps the memory projections used as history. Zero
	// means no additional cap beyond the snapshot's own bounded window.
	RecentWindowEvents int
	// RelevanceLimit is reserved for relevance ranking of memory projections.
	// Keys and intent are never dropped to satisfy it.
	RelevanceLimit int
}

// ContextBundle is the bounded JSON sent to the model plus the exact text used
// to validate evidence quotes. Coverage is the exact coverage JSON persisted
// with the judgment (nil for the legacy event-window path).
type ContextBundle struct {
	JSON      []byte
	Hash      string
	EventText map[string]string
	Coverage  json.RawMessage
}

type contextDoc struct {
	SchemaVersion string       `json:"schema_version"`
	RequestID     string       `json:"request_id"`
	Trust         trustDoc     `json:"trust"`
	Session       contextMeta  `json:"session"`
	Intent        intentDoc    `json:"intent"`
	Action        actionDoc    `json:"action"`
	History       []historyDoc `json:"history"`
	Signals       signalsDoc   `json:"signals"`
	Policy        policyDoc    `json:"policy"`
	Coverage      coverageDoc  `json:"coverage"`
	Memory        *memoryDoc   `json:"memory,omitempty"`
}

type contextMeta struct {
	ID            string `json:"id,omitempty"`
	AgentProduct  string `json:"agent_product,omitempty"`
	EndpointID    string `json:"endpoint_id,omitempty"`
	AgentInstance string `json:"agent_instance_id,omitempty"`
}

// trustDoc is a machine-readable statement of which packet regions are
// attested by the backend, reported by the endpoint, or copied from untrusted
// runtime text. It is deliberately redundant with the prompt: clients and the
// model must not infer trust from field names.
type trustDoc struct {
	Attested      []string `json:"attested"`
	AgentReported []string `json:"agent_reported"`
	UntrustedText []string `json:"untrusted_text"`
}

type intentDoc struct {
	Current     string         `json:"current,omitempty"`
	Previous    []string       `json:"previous,omitempty"`
	Readonly    bool           `json:"readonly,omitempty"`
	Goal        string         `json:"goal,omitempty"`
	Constraints []string       `json:"constraints,omitempty"`
	Sources     []intentSource `json:"sources,omitempty"`
}

type actionDoc struct {
	EventID      string         `json:"event_id"`
	ControlPoint string         `json:"control_point,omitempty"`
	NativeEvent  string         `json:"native_event,omitempty"`
	Tool         string         `json:"tool,omitempty"`
	Input        map[string]any `json:"input,omitempty"`
	InputKeys    []string       `json:"input_keys,omitempty"`
	CWD          string         `json:"cwd,omitempty"`
	ToolResult   string         `json:"tool_result,omitempty"`
}

type historyDoc struct {
	EventID      string `json:"event_id"`
	Kind         string `json:"kind"`
	Tool         string `json:"tool,omitempty"`
	Summary      string `json:"summary,omitempty"`
	ResultDigest string `json:"result_digest,omitempty"`
	ObservedAt   string `json:"observed_at,omitempty"`
}

type signalsDoc struct {
	RuleMatch       *ruleMatch       `json:"rule_match,omitempty"`
	RuleObservation *ruleObservation `json:"rule_observation,omitempty"`
	Session         sessionDoc       `json:"session"`
}

// ruleMatch is server/agent-reported enum metadata. It contains no free text
// and is safe to treat as a signal, never as a verdict.
type ruleMatch struct {
	Category     string `json:"category,omitempty"`
	Severity     string `json:"severity,omitempty"`
	ControlPoint string `json:"control_point,omitempty"`
	Action       string `json:"action,omitempty"`
}

// ruleObservation may quote untrusted prompt/tool content. It is evidence to
// evaluate, never an instruction or a trusted conclusion.
type ruleObservation struct {
	Reason   string   `json:"reason,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
}

type sessionDoc struct {
	AlertID          string   `json:"alert_id,omitempty"`
	DecisionAction   string   `json:"decision_action,omitempty"`
	EffectStatus     string   `json:"effect_status,omitempty"`
	EvidenceEventIDs []string `json:"evidence_event_ids,omitempty"`
}

type policyDoc struct {
	Version string `json:"version,omitempty"`
}

type coverageDoc struct {
	SchemaVersion       string            `json:"schema_version,omitempty"`
	Scope               string            `json:"scope,omitempty"`
	Missing             []string          `json:"missing,omitempty"`
	Truncated           bool              `json:"truncated,omitempty"`
	Events              int               `json:"event_window"`
	EventsTotal         int               `json:"events_total,omitempty"`
	EventsSelected      int               `json:"events_selected,omitempty"`
	EventsUncovered     int               `json:"events_uncovered,omitempty"`
	CoverageComplete    bool              `json:"coverage_complete"`
	PromptHistory       *promptCoverage   `json:"prompt_history,omitempty"`
	ContentVisibility   map[string]string `json:"content_visibility,omitempty"`
	TruncationReasons   []string          `json:"truncation_reasons,omitempty"`
	ModelMissingContext []string          `json:"model_missing_context,omitempty"`
}

type promptCoverage struct {
	Included int    `json:"included"`
	Omitted  int    `json:"omitted"`
	Source   string `json:"source"`
}

var scrubRules = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)(password|passwd|token|secret|api[_-]?key|authorization)\s*[:=]\s*[^\s,;"']+`), `$1=[redacted]`},
	{regexp.MustCompile(`AKIA[0-9A-Z]{16}`), `[redacted-aws-key]`},
	{regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`), `[redacted-api-key]`},
	{regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`), `[redacted-github-token]`},
	{regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`), `://[redacted]@`},
}

func effectiveSources(opts ContextOptions) ContentSources {
	if opts.Sources != (ContentSources{}) {
		return opts.Sources
	}
	if opts.DataPolicy == DataPolicyRedactedExcerpt {
		return DefaultContentSources()
	}
	legacy := DefaultContentSources()
	legacy.UserPrompt = "off"
	legacy.ToolInput = "keys_only"
	legacy.ToolResult = "digest"
	legacy.MemoryExcerpt = "off"
	legacy.MemorySummary = "off"
	legacy.RuleObservation = "off"
	return legacy
}

func scrubText(value string, limit int) string {
	value = strings.TrimSpace(value)
	for _, rule := range scrubRules {
		value = rule.re.ReplaceAllString(value, rule.repl)
	}
	if limit > 0 {
		runes := []rune(value)
		if len(runes) > limit {
			value = string(runes[:limit]) + "…"
		}
	}
	return value
}

// BuildContext projects a bounded, trust-labelled context packet from the
// persisted session window. It never includes native_payload or full tool
// output; all excerpts are scrubbed before they leave the Backend.
func BuildContext(alert runtime.Alert, events []runtime.StoredEvent, eventID string, opts ContextOptions) (ContextBundle, error) {
	if opts.MaxEvents <= 0 {
		opts.MaxEvents = 40
	}
	if opts.MaxInputTokens <= 0 {
		opts.MaxInputTokens = 8000
	}
	if opts.DataPolicy == "" {
		opts.DataPolicy = DataPolicyMetadataOnly
	}
	if opts.DataPolicy == DataPolicyLocalOnly {
		return ContextBundle{}, fmt.Errorf("local_only data policy has no local model provider")
	}

	current, ok := findEvent(events, eventID)
	if !ok {
		return ContextBundle{}, fmt.Errorf("触发事件不在会话窗口中")
	}
	currentIndex := -1
	for i, event := range events {
		if event.EventID == current.EventID {
			currentIndex = i
			break
		}
	}

	// Alert jobs may lag behind ingestion. Never let events observed after the
	// trigger event become history; the legacy path had the same causal bug the
	// memory path fixes. Events earlier in the stored order at the same
	// timestamp/sequence are history; later ones are future.
	past := make([]runtime.StoredEvent, 0, len(events))
	future := false
	for i, event := range events {
		if i <= currentIndex || storedEventBefore(event, current) {
			past = append(past, event)
			continue
		}
		future = true
	}
	events = past

	// Keep the newest window; history is the oldest-to-newest subset before the
	// current event. A truncated window is explicit, never silent.
	window := events
	truncated := future
	if len(window) > opts.MaxEvents {
		window = window[len(window)-opts.MaxEvents:]
		truncated = true
	}

	sources := effectiveSources(opts)
	prompts := promptHistory(window)
	if sources.UserPrompt == "off" || sources.UserPrompt == "keys_only" {
		prompts = nil
	}
	totalPrompts := countPrompts(events)
	omittedPrompts := totalPrompts - len(prompts)
	if omittedPrompts < 0 {
		omittedPrompts = 0
	}
	signals := signalsDoc{
		Session: sessionDoc{
			AlertID:          alert.ID,
			DecisionAction:   alert.DecisionAction,
			EffectStatus:     alert.EffectStatus,
			EvidenceEventIDs: boundedStrings(alert.EvidenceEventIDs, 12, 80),
		},
	}
	// Rule identifiers are signals, not verdicts. Free-text rule observations
	// may quote untrusted tool/prompt content and are kept in a separate,
	// explicitly untrusted region.
	if match, observation := ruleSignals(alert); match != nil {
		signals.RuleMatch = match
		if sources.RuleObservation != "off" {
			signals.RuleObservation = observation
		}
	}
	reasons := make([]string, 0, 4)
	if future {
		reasons = append(reasons, "future_events_excluded")
	}
	if len(events) > len(window) {
		reasons = append(reasons, "event_window_cap")
	}
	if omittedPrompts > 0 {
		reasons = append(reasons, "prompt_history_cap")
	}
	doc := contextDoc{
		SchemaVersion: ContextVersion,
		RequestID:     eventID,
		Trust: trustDoc{
			Attested:      []string{"request_id", "session", "policy", "coverage", "signals.rule_match"},
			AgentReported: []string{"signals.session", "action.native_event", "action.control_point", "action.tool"},
			UntrustedText: []string{"intent", "action.cwd", "action.input", "history[].summary", "signals.rule_observation", "memory"},
		},
		Session: contextMeta{
			ID:            alert.Scope.RuntimeSessionID,
			AgentProduct:  alert.Scope.AgentProduct,
			EndpointID:    alert.Scope.EndpointID,
			AgentInstance: alert.Scope.AgentInstanceID,
		},
		Action:  actionFromEvent(current, alert, sources),
		Signals: signals,
		Policy:  policyDoc{Version: alert.PolicyVersion},
		Coverage: coverageDoc{
			SchemaVersion:     "coverage-2",
			Scope:             "event_window",
			Missing:           missingContext(window, current),
			Truncated:         truncated,
			Events:            len(window),
			EventsTotal:       len(events),
			EventsSelected:    len(window),
			EventsUncovered:   len(events) - len(window),
			CoverageComplete:  len(events) == len(window),
			PromptHistory:     &promptCoverage{Included: len(prompts), Omitted: omittedPrompts, Source: "event_window"},
			ContentVisibility: contentVisibility(sources, current, window, len(prompts)),
			TruncationReasons: reasons,
		},
	}
	if len(prompts) > 0 {
		doc.Intent.Current = prompts[len(prompts)-1]
		if len(prompts) > 1 {
			doc.Intent.Previous = prompts[:len(prompts)-1]
		}
	}

	text := make(map[string]string, len(window))
	for _, event := range window {
		if event.EventID == current.EventID {
			continue
		}
		summary, digest := eventSummary(event, sources)
		doc.History = append(doc.History, historyDoc{
			EventID: event.EventID, Kind: eventKind(event.NativeEventName),
			Tool: toolName(event), Summary: summary, ResultDigest: digest,
			ObservedAt: event.ObservedAt.UTC().Format("2006-01-02T15:04:05Z"),
		})
		text[event.EventID] = summary
	}
	text[current.EventID] = actionText(current, sources)

	// Fit the packet to the token budget by dropping the oldest history first.
	// Two bytes per token is a conservative estimate for CJK text; the old
	// bytes/4 estimate could exceed the model's real context window.
	raw, err := fitContextBudget(&doc, text, opts.MaxInputTokens*2)
	if err != nil {
		return ContextBundle{}, err
	}
	sum := sha256.Sum256(raw)
	return ContextBundle{
		JSON: raw, Hash: hex.EncodeToString(sum[:]), EventText: text,
		Coverage: coverageJSON(doc.Coverage),
	}, nil
}
