package detection

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

func classifyEvent(lower string, fields map[string]any) (FactKind, Actor, string) {
	switch {
	case lower == "userpromptsubmit" || lower == "beforesubmitprompt" || lower == "chat.message" ||
		lower == "message_received" || lower == "llm_input" || lower == "pre_llm_call" || lower == "agent/pre-step":
		return FactPrompt, ActorUser, ""
	case strings.Contains(lower, "pretooluse") || lower == "pretooluse" || lower == "permissionrequest" ||
		lower == "before_tool_call" || lower == "pre_tool_call" || lower == "tool.execute.before" ||
		lower == "tools/pre-execute" || lower == "beforeshellexecution" || lower == "beforemcpexecution" ||
		lower == "beforereadfile" || lower == "beforetabfileread":
		if isMemoryEvent(lower, fields) {
			return FactMemory, ActorAgent, ""
		}
		return FactToolCall, ActorAgent, ""
	case strings.Contains(lower, "posttooluse") || lower == "posttooluse" || lower == "posttoolusefailure" ||
		lower == "after_tool_call" || lower == "post_tool_call" || lower == "tool.execute.after" ||
		lower == "aftershellexecution" || lower == "aftermcpexecution" || lower == "afterfileedit" ||
		lower == "aftertabfileedit":
		return FactToolResult, ActorTool, ""
	case strings.Contains(lower, "assistant") || strings.Contains(lower, "llm_output") || lower == "turn_end" ||
		lower == "message_sent" || lower == "messagedisplay" || lower == "message_display" || lower == "agent/decision":
		return FactToolResult, ActorAgent, ""
	case isMemoryEvent(lower, fields):
		return FactMemory, ActorAgent, ""
	}
	return "", "", "unsupported_event_kind:" + lower
}

func isMemoryEvent(lower string, fields map[string]any) bool {
	if strings.Contains(lower, "memory") {
		return true
	}
	if _, ok := fields["memory_key"]; ok {
		return true
	}
	return false
}

func isAssistantEvent(lower string) bool {
	return strings.Contains(lower, "assistant") || strings.Contains(lower, "llm_output") ||
		lower == "turn_end" || lower == "message_sent" || lower == "messagedisplay" ||
		lower == "message_display" || lower == "agent/decision"
}

func integrityFor(kind FactKind, fields map[string]any) Integrity {
	switch kind {
	case FactPrompt:
		if system, _ := fields["system_instruction"].(bool); system {
			return IntegritySystem
		}
		return IntegrityUserInput
	case FactToolResult, FactFile, FactNetwork, FactMemory:
		return IntegrityToolUntrusted
	case FactMCPTool:
		return IntegrityToolDesc
	case FactToolCall:
		return IntegrityToolTrusted
	default:
		return IntegrityToolUntrusted
	}
}

func isDelegationTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "task", "agent", "dispatch_agent", "delegate", "subagent", "spawn_agent":
		return true
	}
	return false
}

func applyFieldCoverage(fact *Fact, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var entries []struct {
		FieldPath string `json:"field_path"`
		State     string `json:"state"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		fact.Coverage.State = CoveragePartial
		fact.Coverage.Missing = appendUniqueString(fact.Coverage.Missing, "field_coverage_invalid")
		return
	}
	for _, entry := range entries {
		if entry.FieldPath == "" {
			continue
		}
		state := strings.TrimSpace(entry.State)
		fact.Coverage.Fields[entry.FieldPath] = state
		if state == "not_collected" || state == "not_supported" || state == "absent" {
			fact.Coverage.State = CoveragePartial
			fact.Coverage.Missing = appendUniqueString(fact.Coverage.Missing, entry.FieldPath)
		}
	}
}

func normalizedFields(event runtime.StoredEvent) map[string]any {
	var fields map[string]any
	if len(event.Normalized) > 0 {
		_ = json.Unmarshal(event.Normalized, &fields)
	}
	if fields == nil {
		fields = map[string]any{}
	}
	return fields
}

func toolInputMap(fields map[string]any) map[string]any {
	for _, key := range []string{"tool_input", "input", "arguments", "args"} {
		if value, ok := fields[key].(map[string]any); ok {
			return value
		}
		if raw, ok := fields[key].(string); ok && json.Valid([]byte(raw)) {
			var parsed map[string]any
			if json.Unmarshal([]byte(raw), &parsed) == nil {
				return parsed
			}
		}
	}
	return map[string]any{}
}

func firstString(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := fields[key]; ok {
			if text := stringValue(value); text != "" {
				return text
			}
		}
	}
	return ""
}

func firstAnyString(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := fields[key]
		if !ok {
			continue
		}
		if text := stringValue(value); text != "" {
			return text
		}
		raw, err := json.Marshal(value)
		if err == nil && string(raw) != "null" && string(raw) != "{}" && string(raw) != `""` {
			return string(raw)
		}
	}
	return ""
}

func stringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case float64, bool:
		return fmt.Sprint(typed)
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := stringValue(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, " ")
	case map[string]any:
		raw, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(raw)
	default:
		return ""
	}
}

func firstMapString(fields map[string]any, key string) string {
	return stringValue(fields[key])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

var urlPattern = regexp.MustCompile(`https?://[^\s"'<>\x60]+`)

func urlsInText(value string) []string {
	return urlPattern.FindAllString(value, 8)
}

func urlHost(value string) string {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:6])
}

func boundText(value string, maxRunes int) string {
	value = scrubText(strings.Join(strings.Fields(value), " "), maxRunes)
	return value
}

func appendUniqueString(values []string, value string) []string {
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

// baseName is used for entity matching, never as evidence text.
func baseName(path string) string {
	return strings.ToLower(filepath.Base(strings.TrimSpace(path)))
}
