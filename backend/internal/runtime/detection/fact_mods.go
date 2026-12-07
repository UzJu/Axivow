package detection

import (
	"encoding/json"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// modsPromptFact recovers the Mods prompt excerpt from the DLP-scrubbed native
// payload. Structured prompt events keep only prompt_chars in normalized
// fields; without this the detection model never sees user intent in Mods
// sessions. Classic Hook prompts already carry text in normalized fields.
func modsPromptFact(sessionID string, event runtime.StoredEvent) ([]Fact, bool) {
	lower := strings.ToLower(strings.TrimSpace(event.NativeEventName))
	if lower != "modspromptsubmit" {
		return nil, false
	}
	text := modsPromptText(event.NativePayload)
	if text == "" {
		return nil, false
	}
	fact := Fact{
		SchemaVersion: FactSchemaVersion,
		ID:            FactID(sessionID, event.EventID, FactPrompt),
		SessionID:     sessionID,
		Kind:          FactPrompt,
		Actor:         ActorUser,
		Product:       event.AgentProduct,
		Surface:       event.Surface,
		Integrity:     IntegrityUserInput,
		ObservedAt:    event.ObservedAt,
		RawEventID:    event.EventID,
		Data:          DataFact{Excerpt: boundText(text, 2000)},
		Coverage: Coverage{State: CoverageComplete, Fields: map[string]string{
			"prompt_text": "excerpt_included",
		}},
	}
	return []Fact{fact}, true
}

// modsPromptText reads the prompt body from a stored Mods envelope. Text is
// already scrubbed by the Agent DLP pass before it reaches this layer.
func modsPromptText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	if nested, ok := payload["payload"].(map[string]any); ok {
		payload = nested
	}
	for _, key := range []string{"prompt", "text", "value", "content"} {
		switch value := payload[key].(type) {
		case string:
			if strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		case []any:
			blocks := make([]string, 0, len(value))
			for _, entry := range value {
				switch typed := entry.(type) {
				case string:
					if typed != "" {
						blocks = append(blocks, typed)
					}
				case map[string]any:
					if text, ok := typed["text"].(string); ok && text != "" {
						blocks = append(blocks, text)
					}
				}
			}
			if joined := strings.TrimSpace(strings.Join(blocks, "\n")); joined != "" {
				return joined
			}
		case map[string]any:
			if text, ok := value["text"].(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

// modsAppendFact turns a Mods session.append message into a bounded context or
// assistant fact. The body only exists in the native payload; treating the
// event as unsupported would make every Mods session permanently partial.
// User appends stay FactContext rather than FactPrompt: prompt.submit is the
// product-confirmed intent source, and an appended message must not acquire
// user authority on its own.
func modsAppendFact(sessionID string, event runtime.StoredEvent) ([]Fact, bool) {
	lower := strings.ToLower(strings.TrimSpace(event.NativeEventName))
	if lower != "session.append" && lower != "modsappend" {
		return nil, false
	}
	text, role, toolResult := modsAppendMessage(event.NativePayload)
	if text == "" {
		return nil, true
	}
	kind, actor := FactContext, ActorUser
	switch {
	case toolResult:
		// 工具结果以 user 角色追加，但内容是工具侧数据，不能获得用户地位。
		kind, actor = FactToolResult, ActorTool
	case role == "assistant":
		kind, actor = FactToolResult, ActorAgent
	}
	fact := Fact{
		SchemaVersion: FactSchemaVersion,
		ID:            FactID(sessionID, event.EventID, kind),
		SessionID:     sessionID,
		Kind:          kind,
		Actor:         actor,
		Product:       event.AgentProduct,
		Surface:       event.Surface,
		Integrity:     integrityFor(kind, nil),
		ObservedAt:    event.ObservedAt,
		RawEventID:    event.EventID,
		Data:          DataFact{Excerpt: boundText(text, 2000)},
		Coverage:      Coverage{State: CoverageComplete, Fields: map[string]string{}},
	}
	switch {
	case kind == FactToolResult && actor == ActorAgent:
		fact.Coverage.Fields["assistant_text"] = "excerpt_included"
	case kind == FactToolResult:
		fact.Coverage.Fields["tool_result_text"] = "excerpt_included"
	default:
		fact.Coverage.Fields["context_content"] = "excerpt_included"
	}
	return []Fact{fact}, true
}

// modsAppendMessage reads the message role, text blocks and tool-result blocks
// from a stored Mods payload. The envelope wraps the event as
// {payload: {message: {...}}} but the direct {message: {...}} form is accepted
// too. toolResult is true when the message carries a tool_result block; that
// content belongs to the tool, even though it is appended as a user message.
func modsAppendMessage(raw json.RawMessage) (string, string, bool) {
	if len(raw) == 0 {
		return "", "", false
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", "", false
	}
	if nested, ok := payload["payload"].(map[string]any); ok {
		payload = nested
	}
	if message, ok := payload["message"].(map[string]any); ok {
		payload = message
	}
	role, _ := payload["role"].(string)
	role = strings.ToLower(strings.TrimSpace(role))
	switch content := payload["content"].(type) {
	case string:
		return strings.TrimSpace(content), role, false
	case []any:
		blocks := make([]string, 0, len(content))
		toolResult := false
		for _, entry := range content {
			switch typed := entry.(type) {
			case string:
				if typed != "" {
					blocks = append(blocks, typed)
				}
			case map[string]any:
				if blockType, _ := typed["type"].(string); blockType == "tool_result" {
					toolResult = true
					if text := blockText(typed["content"]); text != "" {
						blocks = append(blocks, text)
					}
					continue
				}
				if text, ok := typed["text"].(string); ok && text != "" {
					blocks = append(blocks, text)
				}
			}
		}
		return strings.TrimSpace(strings.Join(blocks, "\n")), role, toolResult
	default:
		return "", role, false
	}
}

// blockText accepts the string and content-block-array shapes used by
// tool_result bodies.
func blockText(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case []any:
		parts := make([]string, 0, len(typed))
		for _, entry := range typed {
			switch block := entry.(type) {
			case string:
				if block != "" {
					parts = append(parts, block)
				}
			case map[string]any:
				if text, ok := block["text"].(string); ok && text != "" {
					parts = append(parts, text)
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}
