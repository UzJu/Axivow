package judgment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/eventsemantics"
)

// This file holds the signal/event projection helpers used by BuildContext:
// how one stored event becomes a bounded history entry, action excerpt or
// coverage declaration. It never sends native payloads or full tool output.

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
