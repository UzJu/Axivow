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
	"github.com/UzJu/Axivow/backend/internal/runtime/eventsemantics"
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
	maxChars := opts.MaxInputTokens * 2
	for {
		raw, err := json.Marshal(doc)
		if err != nil {
			return ContextBundle{}, err
		}
		if len(raw) <= maxChars {
			finalizeCoverage(&doc)
			raw, err = json.Marshal(doc)
			if err != nil {
				return ContextBundle{}, err
			}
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
			finalizeCoverage(&doc)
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
		doc.Coverage.TruncationReasons = appendUnique(doc.Coverage.TruncationReasons, "token_budget_history")
	}
}

// ruleSignals splits alert metadata from free-text observations. Only
// enum/identifier fields are trusted metadata; reason and evidence can quote
// prompt/tool content and must stay in the untrusted region.
func ruleSignals(alert runtime.Alert) (*ruleMatch, *ruleObservation) {
	if alert.Category == "" && alert.Severity == "" &&
		alert.ControlPoint == "" && alert.DecisionAction == "" &&
		alert.Reason == "" && len(alert.Evidence) == 0 {
		return nil, nil
	}
	match := &ruleMatch{
		Category:     alert.Category,
		Severity:     alert.Severity,
		ControlPoint: alert.ControlPoint,
		Action:       alert.DecisionAction,
	}
	observation := &ruleObservation{
		Reason:   scrubText(alert.Reason, 600),
		Evidence: boundedStrings(alert.Evidence, 8, 300),
	}
	return match, observation
}

func countPrompts(events []runtime.StoredEvent) int {
	count := 0
	for _, event := range events {
		if isUserPromptEvent(event) && fieldString(normalizedMap(event), "prompt") != "" {
			count++
		}
	}
	return count
}

func contentVisibility(sources ContentSources, current runtime.StoredEvent, events []runtime.StoredEvent, promptsIncluded int) map[string]string {
	fields := normalizedMap(current)
	visibility := map[string]string{
		"file_content":    "not_collected",
		"mcp_description": "not_collected",
		"assistant_text":  "not_collected",
		"memory":          "not_used",
	}
	if countPrompts(events) == 0 {
		visibility["user_prompt"] = "absent"
	} else if sources.UserPrompt == "off" || sources.UserPrompt == "keys_only" {
		visibility["user_prompt"] = "metadata_only"
	} else if promptsIncluded == 0 {
		visibility["user_prompt"] = "omitted_budget"
	} else if sources.UserPrompt == "bounded" {
		visibility["user_prompt"] = "excerpt_included"
	} else {
		visibility["user_prompt"] = "metadata_only"
	}
	if _, ok := fields["tool_input"]; !ok || sources.ToolInput == "off" {
		visibility["tool_input"] = "absent"
	} else if sources.ToolInput == "bounded" {
		visibility["tool_input"] = "excerpt_included"
	} else {
		visibility["tool_input"] = "metadata_only"
	}
	hasResult := false
	for _, event := range events {
		if isToolResultEvent(event) {
			hasResult = true
			break
		}
	}
	if !hasResult {
		visibility["tool_result"] = "absent"
	} else if sources.ToolResult == "bounded" {
		visibility["tool_result"] = "excerpt_included"
	} else if sources.ToolResult == "off" {
		visibility["tool_result"] = "absent"
	} else {
		visibility["tool_result"] = "digest_only"
	}
	return visibility
}

func finalizeCoverage(doc *contextDoc) {
	selected := len(doc.History) + 1
	doc.Coverage.Events = selected
	doc.Coverage.EventsSelected = selected
	doc.Coverage.EventsUncovered = doc.Coverage.EventsTotal - selected
	if doc.Coverage.EventsUncovered < 0 {
		doc.Coverage.EventsUncovered = 0
	}
	doc.Coverage.CoverageComplete = doc.Coverage.EventsUncovered == 0
	if !doc.Coverage.CoverageComplete && doc.Coverage.PromptHistory != nil {
		doc.Coverage.PromptHistory.Source = "event_window"
	}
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

func actionFromEvent(event runtime.StoredEvent, alert runtime.Alert, sources ContentSources) actionDoc {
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
	if sources.ToolResult == "bounded" {
		// 不同产品的工具结果字段名不同：Claude Code 用 tool_response，
		// DeepSeek Harness 用 tool_result；两者都只发送脱敏后的正文。
		for _, key := range []string{"tool_response", "tool_result"} {
			result, ok := fields[key]
			if !ok {
				continue
			}
			if raw, err := json.Marshal(result); err == nil {
				doc.ToolResult = scrubText(string(raw), 1200)
				break
			}
		}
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
	if sources.ToolInput != "off" {
		doc.InputKeys = keys
	}
	if sources.ToolInput == "bounded" {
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

func actionText(event runtime.StoredEvent, sources ContentSources) string {
	doc := actionFromEvent(event, runtime.Alert{}, sources)
	parts := []string{event.NativeEventName}
	if doc.Tool != "" {
		parts = append(parts, "tool="+doc.Tool)
	}
	if sources.UserPrompt == "bounded" {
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
	if doc.ToolResult != "" {
		parts = append(parts, "tool_result="+doc.ToolResult)
	}
	return strings.Join(parts, " ")
}

func promptHistory(events []runtime.StoredEvent) []string {
	var out []string
	for _, event := range events {
		if !isUserPromptEvent(event) {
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

// isUserPromptEvent applies the shared source rule to one stored event. The
// legacy event-window path must not treat role=system, Skill content or
// aggregated input as user intent, and must recognize product-native user
// events such as DeepSeek Harness user/message.
func isUserPromptEvent(event runtime.StoredEvent) bool {
	return eventsemantics.Classify(event.AgentProduct, event.NativeEventName, normalizedMap(event)).UserIntent
}

func isToolResultEvent(event runtime.StoredEvent) bool {
	verdict := eventsemantics.Classify(event.AgentProduct, event.NativeEventName, normalizedMap(event))
	return verdict.Role == eventsemantics.RoleToolResult
}

func eventKind(name string) string {
	switch name {
	case "UserPromptSubmit", "user/message":
		return "user_prompt"
	case "PreToolUse", "PermissionRequest", "before_tool_call", "preToolUse", "tool.execute.before",
		"tools/pre-execute", "tool/call":
		return "tool_start"
	case "PostToolUse", "PostToolUseFailure", "after_tool_call", "postToolUse", "tool.execute.after",
		"tool/result":
		return "tool_end"
	case "AxivowPolicyDecision":
		return "policy_decision"
	default:
		return "event"
	}
}

func eventSummary(event runtime.StoredEvent, sources ContentSources) (string, string) {
	fields := normalizedMap(event)
	tool := fieldString(fields, "tool_name")
	parts := []string{event.NativeEventName}
	if tool != "" {
		parts = append(parts, "tool="+tool)
	}
	if sources.ToolInput == "bounded" {
		if input, ok := fields["tool_input"].(map[string]any); ok {
			for _, key := range []string{"command", "file_path", "path", "url"} {
				if value, ok := input[key].(string); ok && value != "" {
					parts = append(parts, key+"="+scrubText(value, 500))
				}
			}
		}
	}
	if sources.UserPrompt == "bounded" {
		if prompt := fieldString(fields, "prompt"); prompt != "" {
			parts = append(parts, "prompt="+scrubText(prompt, 500))
		}
	}
	if sources.ToolResult == "bounded" {
		for _, key := range []string{"tool_response", "tool_result"} {
			result, ok := fields[key]
			if !ok {
				continue
			}
			if raw, err := json.Marshal(result); err == nil {
				parts = append(parts, "tool_result="+scrubText(string(raw), 500))
				break
			}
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
		if isUserPromptEvent(event) {
			hasPrompt = true
		}
		if isToolResultEvent(event) {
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
