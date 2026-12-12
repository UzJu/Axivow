package conversation

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// parsedEvent is one stored event enriched with its TraceProfile message role.
type parsedEvent struct {
	index       int
	event       runtime.StoredEvent
	profileID   string
	role        string
	messageRole string
	endStatus   string
	// aliasOf marks a supplementary tool event (Cursor before*/after* hooks)
	// that describes the same native call as the named generic event.
	aliasOf string
	// aliasStart is the alias start event an alias end belongs to (for example
	// afterShellExecution closes beforeShellExecution), resolved from the
	// profile's pair_with relation.
	aliasStart string
	// toolNameHint is the profile-declared display name for tool events whose
	// payload carries no tool_name.
	toolNameHint string
	fields       map[string]any
	// payload is only populated for sensitive callers.
	payload map[string]any
	// modsAppend marks a Mods session.append event. Its user/assistant role and
	// body only exist in the native payload, so the message role is resolved at
	// parse time and appends never open a new paged turn.
	modsAppend bool
}

func parseEvents(events []runtime.StoredEvent, profiles []runtime.TraceProfile, sensitive bool) []parsedEvent {
	// aliasEndOf maps an alias end event to the alias start event it closes
	// (afterShellExecution -> beforeShellExecution). The profile declares the
	// reverse direction through pair_with on the start event.
	aliasEndOf := map[string]string{}
	for _, profile := range profiles {
		for _, declared := range profile.Events {
			if declared.Role == runtime.RoleToolStart && declared.AliasOf != "" && declared.PairWith != "" {
				aliasEndOf[declared.PairWith] = declared.Name
			}
		}
	}
	out := make([]parsedEvent, 0, len(events))
	for i, event := range events {
		parsed := parsedEvent{
			index:  i,
			event:  event,
			fields: decodeObject(event.Normalized),
		}
		if sensitive {
			parsed.payload = decodeObject(event.NativePayload)
		}
		if profile, declared, ok := runtime.LookupEvent(profiles, event.NativeEventName); ok {
			parsed.profileID = profile.ID
			parsed.role = declared.Role
			parsed.messageRole = declared.MessageRole
			parsed.endStatus = declared.EndStatus
			parsed.aliasOf = declared.AliasOf
			parsed.toolNameHint = declared.ToolName
			if declared.AliasOf != "" && declared.Role == runtime.RoleToolEnd {
				parsed.aliasStart = aliasEndOf[event.NativeEventName]
				if parsed.aliasStart == "" {
					parsed.aliasStart = event.NativeEventName
				}
			}
		}
		applyModsSemantics(&parsed, sensitive)
		out = append(out, parsed)
	}
	return out
}

func decodeObject(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	return obj
}

// lookupField reads a field from the normalized object or, for sensitive
// callers, from the scrubbed native payload. Product payloads wrap the real
// event in `payload`; the lookup is deliberately shallow and bounded.
func (p parsedEvent) lookupField(key string) (any, bool) {
	if value, ok := directField(p.fields, key); ok {
		return value, true
	}
	return nestedField(p.payload, key, 2)
}

func directField(obj map[string]any, key string) (any, bool) {
	if obj == nil {
		return nil, false
	}
	value, ok := obj[key]
	return value, ok
}

func nestedField(obj map[string]any, key string, depth int) (any, bool) {
	if obj == nil || depth < 0 {
		return nil, false
	}
	if value, ok := obj[key]; ok {
		return value, true
	}
	for _, wrapper := range []string{"payload", "message", "data", "event"} {
		if inner, ok := obj[wrapper].(map[string]any); ok {
			if value, ok := nestedField(inner, key, depth-1); ok {
				return value, true
			}
		}
	}
	return nil, false
}

func stringField(obj map[string]any, keys ...string) string {
	for _, key := range keys {
		if obj == nil {
			return ""
		}
		if value, ok := obj[key]; ok {
			if text := asText(value); text != "" {
				return text
			}
		}
	}
	return ""
}

// textFromValue renders structured values as compact text. Strings pass
// through unchanged so a tool input string is not double-encoded.
func textFromValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case json.Number:
		return typed.String()
	case bool:
		return strconv.FormatBool(typed)
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(encoded)
	}
}

func asText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

func asBoundedText(value any) (string, bool) {
	return boundText(textFromValue(value), MaxItemBytes)
}

// boundText truncates a body to at most max bytes without splitting UTF-8.
// The ellipsis marker is added beyond the budget on purpose so the value stays
// readable; text_state=truncated carries the factual signal.
func boundText(text string, max int) (string, bool) {
	if len(text) <= max {
		return text, false
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…", true
}

func hasDLPMarker(fields map[string]any) bool {
	if fields == nil {
		return false
	}
	_, ok := fields["_axivow_dlp"]
	return ok
}

// promptProjection extracts the user prompt without ever reading native
// payloads for non-sensitive callers.
func promptProjection(p parsedEvent, sensitive bool) (text, source, state string) {
	if prompt := stringField(p.fields, "prompt"); prompt != "" {
		state = TextObserved
		if hasDLPMarker(p.fields) {
			state = TextRedacted
		}
		return prompt, SourceNormalized, state
	}
	if sensitive {
		for _, key := range []string{"prompt", "text", "content"} {
			value, ok := nestedField(p.payload, key, 2)
			if !ok {
				continue
			}
			if prompt := asText(value); prompt != "" {
				state = TextObserved
				if hasDLPMarker(p.fields) {
					state = TextRedacted
				}
				return prompt, SourceNativePayload, state
			}
		}
	}
	// Mods structured events keep prompt_chars/prompt_items only; it is
	// metadata, not a body, and must not be rendered as content.
	if _, ok := p.fields["prompt_chars"]; ok {
		return "", SourceNormalized, TextNotObserved
	}
	return "", SourceNormalized, TextNotObserved
}

// assistantChunk extracts one assistant delta. It returns ok=false when the
// event carries no delta text and no final marker.
func assistantChunk(p parsedEvent, sensitive bool) (text, messageID string, index int, hasIndex, final, ok bool) {
	messageID = stringField(p.fields, "message_id")
	if value, found := directField(p.fields, "message_index"); found {
		if parsed, valid := integerValue(value); valid {
			index, hasIndex = parsed, true
		}
	}
	if value, found := directField(p.fields, "final"); found {
		if flag, valid := value.(bool); valid {
			final = flag
		}
	}
	if sensitive {
		if messageID == "" {
			if value, found := nestedField(p.payload, "message_id", 2); found {
				messageID = asText(value)
			}
		}
		if !hasIndex {
			for _, key := range []string{"message_index", "index"} {
				if value, found := nestedField(p.payload, key, 2); found {
					if parsed, valid := integerValue(value); valid {
						index, hasIndex = parsed, true
						break
					}
				}
			}
		}
		if !final {
			if value, found := nestedField(p.payload, "final", 2); found {
				if flag, valid := value.(bool); valid {
					final = flag
				}
			}
		}
		if value, found := directField(p.fields, "text_delta"); found {
			if delta := asText(value); delta != "" {
				return delta, messageID, index, hasIndex, final, true
			}
		}
		for _, key := range []string{"delta", "text_delta"} {
			if value, found := nestedField(p.payload, key, 2); found {
				if delta := asText(value); delta != "" {
					return delta, messageID, index, hasIndex, final, true
				}
			}
		}
	}
	if final {
		return "", messageID, index, hasIndex, true, true
	}
	return "", messageID, index, hasIndex, final, false
}

func integerValue(value any) (int, bool) {
	switch typed := value.(type) {
	case float64:
		return int(typed), true
	case json.Number:
		parsed, err := typed.Int64()
		return int(parsed), err == nil
	case int:
		return typed, true
	default:
		return 0, false
	}
}

// toolID reads the native tool correlation id from the normalized fields or,
// for sensitive callers, the payload.
func toolID(p parsedEvent) string {
	if value, ok := directField(p.fields, "tool_use_id"); ok {
		if text := asText(value); text != "" {
			return text
		}
	}
	if p.event.NativeToolID != "" {
		return p.event.NativeToolID
	}
	if value, ok := nestedField(p.payload, "tool_use_id", 2); ok {
		return asText(value)
	}
	return ""
}

func toolName(p parsedEvent) string {
	if value, ok := directField(p.fields, "tool_name"); ok {
		if text := asText(value); text != "" {
			return text
		}
	}
	if isModsToolEvent(p.event.NativeEventName) {
		// Structured Mods tool events keep only the tool identity, not values.
		if value, ok := directField(p.fields, "tool"); ok {
			if text := asText(value); text != "" {
				return text
			}
		}
		if ref := stringField(p.fields, "tool_ref"); ref != "" {
			return ref
		}
	}
	if value, ok := nestedField(p.payload, "tool_name", 2); ok {
		return asText(value)
	}
	return p.toolNameHint
}

func toolInput(p parsedEvent) (string, bool, bool) {
	if value, ok := directField(p.fields, "tool_input"); ok {
		return boundedToolInput(value)
	}
	if value, ok := nestedField(p.payload, "tool_input", 2); ok {
		return boundedToolInput(value)
	}
	return "", false, false
}

// boundedToolInput prefers the command field so shell tool cards read like the
// original invocation instead of a JSON blob.
func boundedToolInput(value any) (string, bool, bool) {
	if object, ok := value.(map[string]any); ok {
		if command := asText(object["command"]); command != "" {
			return boundedSummary(command)
		}
	}
	return boundedSummary(value)
}

func toolOutput(p parsedEvent) (string, bool, bool) {
	// Harness 的 tool/result 归一化键是 tool_result；Claude Code 用
	// tool_response。两者都是工具结果正文，不能只认后者。
	for _, key := range []string{"tool_response", "tool_result"} {
		if value, ok := directField(p.fields, key); ok {
			return boundedSummary(value)
		}
		if value, ok := nestedField(p.payload, key, 2); ok {
			return boundedSummary(value)
		}
	}
	return "", false, false
}

func boundedSummary(value any) (string, bool, bool) {
	text, cut := asBoundedText(value)
	if text == "" && !cut {
		return "", false, false
	}
	return text, true, cut
}

func fieldString(p parsedEvent, keys ...string) string {
	for _, key := range keys {
		if value, ok := directField(p.fields, key); ok {
			if text := asText(value); text != "" {
				return text
			}
		}
	}
	return ""
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// joinDelta concatenates chunks without inserting separators. Streaming deltas
// already contain their own whitespace; adding separators would corrupt code.
func joinDelta(chunks []string) string {
	return strings.Join(chunks, "")
}
