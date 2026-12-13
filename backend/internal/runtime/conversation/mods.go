package conversation

import (
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Mods stores normalized event names (ModsTurnComplete, ModsToolCall, ...) that
// the Mods TraceProfile only partially registers. The conversation projection
// resolves their message/tool semantics here instead of guessing from the
// profile so a Mods-only or mixed session still renders users, answers and
// tool invocations.
const (
	modsTurnStart     = "ModsTurnStart"
	modsTurnStep      = "ModsTurnStep"
	modsTurnComplete  = "ModsTurnComplete"
	modsToolCall      = "ModsToolCall"
	modsToolCheck     = "ModsToolCheck"
	modsToolDescribe  = "ModsToolDescribe"
	modsSessionAppend = "session.append"
)

// Final body priorities. A turn can carry the same reply through two event
// families (classic Hook Stop plus Mods turn.complete); the highest-priority
// body wins, equal bodies dedupe by text.
const (
	finalPriorityAppend    = 1
	finalPriorityModsFinal = 2
	finalPriorityHook      = 3
)

func applyModsSemantics(p *parsedEvent, sensitive bool) {
	switch p.event.NativeEventName {
	case modsTurnStart:
		if p.role == "" {
			p.role = runtime.RoleTurnStart
		}
	case modsTurnStep:
		if p.role == "" {
			p.role = runtime.RolePoint
		}
	case modsTurnComplete:
		if p.role == "" {
			p.role = runtime.RoleTurnEnd
		}
		p.messageRole = runtime.MessageRoleAssistantFinal
	case modsToolCall:
		// The Mods profile registers the normalized names for catalog coverage
		// with a point role; tool semantics are resolved here, not by the
		// profile, so this role must override the profile's point role.
		p.role = runtime.RoleToolStart
	case modsSessionAppend:
		p.modsAppend = true
		if !sensitive {
			// The message role lives only in the native payload; without
			// runtime:read_sensitive the event stays a system anchor so no role
			// is guessed from content the caller may not see.
			return
		}
		switch modsMessageRole(p.payload) {
		case "user":
			p.messageRole = runtime.MessageRoleUser
		case "assistant":
			p.messageRole = runtime.MessageRoleAssistantFinal
		}
	}
}

func isModsToolEvent(name string) bool {
	switch name {
	case modsToolCall, modsToolCheck, modsToolDescribe:
		return true
	}
	return false
}

// modsMessageText returns the message content of a session.append payload.
// Content arrays are joined from their text blocks; non-text blocks are not
// rendered as a body.
func modsMessageText(payload map[string]any) string {
	message := modsMessageObject(payload)
	if message == nil {
		return ""
	}
	switch content := message["content"].(type) {
	case string:
		return content
	case []any:
		blocks := make([]string, 0, len(content))
		for _, entry := range content {
			text := ""
			switch typed := entry.(type) {
			case string:
				text = typed
			case map[string]any:
				text = asText(typed["text"])
			}
			if text != "" {
				blocks = append(blocks, text)
			}
		}
		return strings.Join(blocks, "\n")
	default:
		return ""
	}
}

func modsMessageRole(payload map[string]any) string {
	message := modsMessageObject(payload)
	if message == nil {
		return ""
	}
	role, _ := message["role"].(string)
	return strings.ToLower(strings.TrimSpace(role))
}

// modsMessageObject finds the `message` object in a stored Mods payload. The
// envelope wraps the event as {payload: {message: {...}}} but direct bodies are
// also accepted.
func modsMessageObject(payload map[string]any) map[string]any {
	if payload == nil {
		return nil
	}
	if value, ok := nestedField(payload, "message", 2); ok {
		if object, ok := value.(map[string]any); ok {
			return object
		}
	}
	return nil
}

// finalProjection is the assistant body one final event contributes.
type finalProjection struct {
	text     string
	source   string
	hasBody  bool
	priority int
}

// assistantFinal resolves an assistant final body from the event family:
// classic Hook Stop (normalized last_assistant_message, then the scrubbed
// native payload for the classic fallback), Mods turn.complete answer, and
// Mods session.append assistant messages. Bodies are only read for sensitive
// callers; non-sensitive viewers still get an item marked permission_denied
// because the final event type itself already proves a reply exists.
func assistantFinal(p parsedEvent, sensitive bool) finalProjection {
	switch p.event.NativeEventName {
	case modsTurnComplete:
		out := finalProjection{source: SourceNativePayload, priority: finalPriorityModsFinal}
		if sensitive {
			if value, ok := nestedField(p.payload, "answer", 2); ok {
				if text := asText(value); text != "" {
					out.text, out.hasBody = text, true
				}
			}
		}
		return out
	case modsSessionAppend:
		out := finalProjection{source: SourceNativePayload, priority: finalPriorityAppend}
		if sensitive {
			if text := modsMessageText(p.payload); text != "" {
				out.text, out.hasBody = text, true
			}
		}
		return out
	}
	out := finalProjection{source: SourceNormalized, priority: finalPriorityHook}
	// Different products name the final assistant body differently. Prefer the
	// Claude/Codex field, then the product-specific normalized field, then the
	// scrubbed native payload. Only the final role reaches this function, so a
	// generic `text`/`output` cannot accidentally read a tool result.
	for _, key := range []string{"last_assistant_message", "response", "text", "task_result", "output"} {
		if text := stringField(p.fields, key); text != "" {
			out.text, out.hasBody = text, true
			return out
		}
	}
	if sensitive {
		for _, key := range []string{"last_assistant_message", "response", "text", "task_result", "output"} {
			if value, ok := nestedField(p.payload, key, 2); ok {
				out.source = SourceNativePayload
				if text := asText(value); text != "" {
					out.text, out.hasBody = text, true
					return out
				}
			}
		}
	}
	return out
}
