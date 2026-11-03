package judgment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const ContextVersion = "runtime-context-2"

// ContextOptions bounds what one judgment request may send to a model.
type ContextOptions struct {
	DataPolicy     DataPolicy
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
	RuleFindings []ruleSignal `json:"rule_findings,omitempty"`
	Session      sessionDoc   `json:"session"`
}

type ruleSignal struct {
	RuleID       string   `json:"rule_id,omitempty"`
	Category     string   `json:"category,omitempty"`
	Severity     string   `json:"severity,omitempty"`
	ControlPoint string   `json:"control_point,omitempty"`
	Action       string   `json:"action,omitempty"`
	RuleMode     string   `json:"rule_mode,omitempty"`
	Reason       string   `json:"reason,omitempty"`
	Evidence     []string `json:"evidence,omitempty"`
}

type sessionDoc struct {
	AlertID          string   `json:"alert_id,omitempty"`
	DecisionAction   string   `json:"decision_action,omitempty"`
	EffectStatus     string   `json:"effect_status,omitempty"`
	EvidenceEventIDs []string `json:"evidence_event_ids,omitempty"`
}

type policyDoc struct {
	Version string `json:"version,omitempty"`
	RuleID  string `json:"rule_id,omitempty"`
}

type coverageDoc struct {
	Missing   []string `json:"missing,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
	Events    int      `json:"event_window"`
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

	prompts := promptHistory(window)
	signals := signalsDoc{
		Session: sessionDoc{
			AlertID:          alert.ID,
			DecisionAction:   alert.DecisionAction,
			EffectStatus:     alert.EffectStatus,
			EvidenceEventIDs: boundedStrings(alert.EvidenceEventIDs, 12, 80),
		},
	}
	// Continuous session adjudication has no alert or rule. An empty
	// rule_findings list is honest: the model must judge the event from the
	// session context, not from a fabricated rule signal.
	if findings := ruleSignals(alert); len(findings) > 0 {
		signals.RuleFindings = findings
	}
	doc := contextDoc{
		SchemaVersion: ContextVersion,
		RequestID:     eventID,
		Session: contextMeta{
			ID:            alert.Scope.RuntimeSessionID,
			AgentProduct:  alert.Scope.AgentProduct,
			EndpointID:    alert.Scope.EndpointID,
			AgentInstance: alert.Scope.AgentInstanceID,
		},
		Action:  actionFromEvent(current, alert, opts.DataPolicy),
		Signals: signals,
		Policy:  policyDoc{Version: alert.PolicyVersion, RuleID: alert.RuleID},
		Coverage: coverageDoc{
			Missing:   missingContext(window, current),
			Truncated: truncated,
			Events:    len(window),
		},
	}
	if len(prompts) > 0 && opts.DataPolicy == DataPolicyRedactedExcerpt {
		doc.Intent.Current = prompts[len(prompts)-1]
		if len(prompts) > 1 {
			doc.Intent.Previous = prompts[:len(prompts)-1]
		}
	}
	if len(prompts) > 0 && opts.DataPolicy != DataPolicyRedactedExcerpt {
		doc.Coverage.Missing = append(doc.Coverage.Missing, "user_prompt_excerpt")
	}

	text := make(map[string]string, len(window))
	for _, event := range window {
		if event.EventID == current.EventID {
			continue
		}
		summary, digest := eventSummary(event, opts.DataPolicy)
		doc.History = append(doc.History, historyDoc{
			EventID: event.EventID, Kind: eventKind(event.NativeEventName),
			Tool: toolName(event), Summary: summary, ResultDigest: digest,
			ObservedAt: event.ObservedAt.UTC().Format("2006-01-02T15:04:05Z"),
		})
		text[event.EventID] = summary
	}
	text[current.EventID] = actionText(current, opts.DataPolicy)

	// Fit the packet to the token budget by dropping the oldest history first.
	// Two bytes per token is a conservative estimate for CJK text; the old
	// bytes/4 estimate could exceed the model's real context window.
	maxChars := opts.MaxInputTokens * 2
	for {
		raw, err := json.Marshal(doc)
		if err != nil {
			return ContextBundle{}, err
		}
		if len(raw) <= maxChars {
			sum := sha256.Sum256(raw)
			return ContextBundle{
				JSON: raw, Hash: hex.EncodeToString(sum[:]), EventText: text,
				Coverage: coverageJSON(doc.Coverage),
			}, nil
		}
		if len(doc.History) == 0 {
			// The fixed part cannot be reduced further. Mark truncation and
			// trim the action excerpt rather than silently exceeding budget.
			doc.Coverage.Truncated = true
			if len(doc.Action.Input) > 0 {
				doc.Action.Input = nil
			}
			raw, err = json.Marshal(doc)
			if err != nil {
				return ContextBundle{}, err
			}
			if len(raw) > maxChars {
				return ContextBundle{}, fmt.Errorf("研判上下文超过 token 预算")
			}
			sum := sha256.Sum256(raw)
			return ContextBundle{
				JSON: raw, Hash: hex.EncodeToString(sum[:]), EventText: text,
				Coverage: coverageJSON(doc.Coverage),
			}, nil
		}
		oldest := doc.History[0]
		delete(text, oldest.EventID)
		doc.History = doc.History[1:]
		doc.Coverage.Events--
		doc.Coverage.Truncated = true
	}
}

// ruleSignals projects the alert's deterministic rule hit. It returns nil when
// there is nothing to report (continuous session events carry no rule), so the
// context never invents an empty rule finding.
func ruleSignals(alert runtime.Alert) []ruleSignal {
	if alert.RuleID == "" && alert.Category == "" && alert.Severity == "" &&
		alert.ControlPoint == "" && alert.DecisionAction == "" && alert.RuleMode == "" &&
		alert.Reason == "" && len(alert.Evidence) == 0 {
		return nil
	}
	return []ruleSignal{{
		RuleID:       alert.RuleID,
		Category:     alert.Category,
		Severity:     alert.Severity,
		ControlPoint: alert.ControlPoint,
		Action:       alert.DecisionAction,
		RuleMode:     alert.RuleMode,
		Reason:       scrubText(alert.Reason, 600),
		Evidence:     boundedStrings(alert.Evidence, 8, 300),
	}}
}

func findEvent(events []runtime.StoredEvent, eventID string) (runtime.StoredEvent, bool) {
	for _, event := range events {
		if event.EventID == eventID {
			return event, true
		}
	}
	return runtime.StoredEvent{}, false
}

// storedEventBefore applies the same strict timeline order as the memory
// projection: earlier observed_at, or the same instant with a smaller sequence.
func storedEventBefore(event, current runtime.StoredEvent) bool {
	if event.EventID == current.EventID {
		return false
	}
	if event.ObservedAt.Before(current.ObservedAt) {
		return true
	}
	return event.ObservedAt.Equal(current.ObservedAt) && event.Sequence < current.Sequence
}

func normalizedMap(event runtime.StoredEvent) map[string]any {
	var fields map[string]any
	if len(event.Normalized) > 0 {
		_ = json.Unmarshal(event.Normalized, &fields)
	}
	if fields == nil {
		fields = map[string]any{}
	}
	return fields
}

func fieldString(fields map[string]any, key string) string {
	value, _ := fields[key].(string)
	return scrubText(value, 1000)
}

func toolName(event runtime.StoredEvent) string {
	return fieldString(normalizedMap(event), "tool_name")
}

func actionFromEvent(event runtime.StoredEvent, alert runtime.Alert, policy DataPolicy) actionDoc {
	fields := normalizedMap(event)
	doc := actionDoc{
		EventID:      event.EventID,
		ControlPoint: alert.ControlPoint,
		NativeEvent:  event.NativeEventName,
		Tool:         fieldString(fields, "tool_name"),
		CWD:          fieldString(fields, "cwd"),
	}
	if doc.ControlPoint == "" {
		doc.ControlPoint = event.NativeEventName
	}
	input, _ := fields["tool_input"].(map[string]any)
	if len(input) == 0 {
		return doc
	}
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	doc.InputKeys = keys
	if policy == DataPolicyRedactedExcerpt {
		doc.Input = map[string]any{}
		for _, key := range keys {
			switch key {
			case "command", "file_path", "path", "url", "query", "pattern":
				if value, ok := input[key].(string); ok {
					doc.Input[key] = scrubText(value, 1200)
				}
			}
		}
	}
	return doc
}

func actionText(event runtime.StoredEvent, policy DataPolicy) string {
	doc := actionFromEvent(event, runtime.Alert{}, policy)
	parts := []string{event.NativeEventName}
	if doc.Tool != "" {
		parts = append(parts, "tool="+doc.Tool)
	}
	if policy == DataPolicyRedactedExcerpt {
		fields := normalizedMap(event)
		if prompt := fieldString(fields, "prompt"); prompt != "" {
			parts = append(parts, "prompt="+prompt)
		}
	}
	for key, value := range doc.Input {
		if text, ok := value.(string); ok && text != "" {
			parts = append(parts, key+"="+text)
		}
	}
	return strings.Join(parts, " ")
}

func promptHistory(events []runtime.StoredEvent) []string {
	var out []string
	for _, event := range events {
		if event.NativeEventName != "UserPromptSubmit" {
			continue
		}
		prompt := fieldString(normalizedMap(event), "prompt")
		if prompt != "" {
			out = append(out, prompt)
		}
	}
	if len(out) > 3 {
		out = out[len(out)-3:]
	}
	return out
}

func eventKind(name string) string {
	switch name {
	case "UserPromptSubmit":
		return "user_prompt"
	case "PreToolUse", "PermissionRequest", "before_tool_call", "preToolUse", "tool.execute.before":
		return "tool_start"
	case "PostToolUse", "PostToolUseFailure", "after_tool_call", "postToolUse", "tool.execute.after":
		return "tool_end"
	case "AxivowPolicyDecision":
		return "policy_decision"
	default:
		return "event"
	}
}

func eventSummary(event runtime.StoredEvent, policy DataPolicy) (string, string) {
	fields := normalizedMap(event)
	tool := fieldString(fields, "tool_name")
	parts := []string{event.NativeEventName}
	if tool != "" {
		parts = append(parts, "tool="+tool)
	}
	if policy == DataPolicyRedactedExcerpt {
		if input, ok := fields["tool_input"].(map[string]any); ok {
			for _, key := range []string{"command", "file_path", "path", "url"} {
				if value, ok := input[key].(string); ok && value != "" {
					parts = append(parts, key+"="+scrubText(value, 500))
				}
			}
		}
		if prompt := fieldString(fields, "prompt"); prompt != "" {
			parts = append(parts, "prompt="+scrubText(prompt, 500))
		}
	}
	digest := ""
	raw := event.NativePayload
	if len(raw) == 0 {
		raw = event.Normalized
	}
	if len(raw) > 0 {
		sum := sha256.Sum256(raw)
		digest = "sha256:" + hex.EncodeToString(sum[:8])
	}
	return strings.Join(parts, " "), digest
}

func missingContext(events []runtime.StoredEvent, current runtime.StoredEvent) []string {
	var missing []string
	hasPrompt := false
	hasResult := false
	for _, event := range events {
		if event.NativeEventName == "UserPromptSubmit" {
			hasPrompt = true
		}
		if event.NativeEventName == "PostToolUse" || event.NativeEventName == "PostToolUseFailure" {
			hasResult = true
		}
	}
	if !hasPrompt {
		missing = append(missing, "user_prompt")
	}
	if !hasResult && eventKind(current.NativeEventName) == "tool_start" {
		missing = append(missing, "tool_result")
	}
	fields := normalizedMap(current)
	if _, ok := fields["tool_input"]; !ok && eventKind(current.NativeEventName) == "tool_start" {
		missing = append(missing, "tool_input")
	}
	return missing
}

// coverageJSON serializes the bounded coverage declaration stored with a
// judgment. It never contains event or prompt text.
func coverageJSON(coverage coverageDoc) json.RawMessage {
	raw, err := json.Marshal(coverage)
	if err != nil {
		return nil
	}
	return raw
}

func boundedStrings(values []string, maxItems, maxLen int) []string {
	if len(values) > maxItems {
		values = values[:maxItems]
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if len(out) >= maxItems {
			break
		}
		out = append(out, scrubText(value, maxLen))
	}
	return out
}
