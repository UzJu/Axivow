package modsbridge

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// 规范化 Mods 事件名。未列出的官方事件保留原生名称，避免把未结构化的
// 事件伪装成已理解语义。
const (
	EventToolDescribe = "ModsToolDescribe"
	EventToolCall     = "ModsToolCall"
	EventToolCheck    = "ModsToolCheck"
	EventTurnStart    = "ModsTurnStart"
	EventTurnStep     = "ModsTurnStep"
	EventTurnComplete = "ModsTurnComplete"
	EventAgentSpawn   = "ModsAgentSpawn"
	EventSessionUsage = "ModsSessionUsage"
)

var normalizedEventNames = map[string]string{
	"tool.describe": EventToolDescribe,
	"tool.call":     EventToolCall,
	"tool.check":    EventToolCheck,
	"turn.start":    EventTurnStart,
	"turn.step":     EventTurnStep,
	"turn.complete": EventTurnComplete,
	"agent.spawn":   EventAgentSpawn,
	"session.usage": EventSessionUsage,
}

// NormalizedEventName 把 Mods 原生事件名映射为稳定的运行时事件名。
// prompt.* 事件映射为 ModsPrompt<Suffix>，例如 prompt.submit →
// ModsPromptSubmit。未知事件保留原名。
func NormalizedEventName(name string) string {
	if normalized, ok := normalizedEventNames[name]; ok {
		return normalized
	}
	const promptPrefix = "prompt."
	if strings.HasPrefix(name, promptPrefix) {
		suffix := name[len(promptPrefix):]
		if suffix != "" && !strings.Contains(suffix, ".") {
			return "ModsPrompt" + strings.ToUpper(suffix[:1]) + suffix[1:]
		}
	}
	return name
}

// ParsedEvent 是 Mods 插件信封的结构化视图。Envelope 保留完整顶层对象
// （未知字段不会丢弃），Payload 指向 envelope.payload；信封没有对象 payload
// 时退化为顶层对象，以兼容直接提交原生事件体的调用方。
type ParsedEvent struct {
	Name         string
	Envelope     map[string]any
	Payload      map[string]any
	SessionID    string
	Diagnostics  []any
	Truncated    bool
	PayloadChars int64
	Coalesced    int64
	Valid        bool
}

// ParseEvent 解析插件提交的 JSON 信封。解析失败返回 Valid=false 与空字段，
// 调用方仍应记录覆盖缺口而不是静默丢弃。
func ParseEvent(name string, body []byte) ParsedEvent {
	parsed := ParsedEvent{Name: name, Envelope: map[string]any{}, Payload: map[string]any{}}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var envelope map[string]any
	if err := dec.Decode(&envelope); err != nil || envelope == nil {
		return parsed
	}
	parsed.Valid = true
	parsed.Envelope = envelope
	if payload, ok := envelope["payload"].(map[string]any); ok {
		parsed.Payload = payload
	} else {
		parsed.Payload = envelope
	}
	parsed.SessionID = firstString(envelope, "sessionId", "session_id", "sessionID")
	if parsed.SessionID == "" {
		parsed.SessionID = firstString(parsed.Payload, "sessionId", "session_id", "sessionID")
	}
	if parsed.SessionID == "" {
		if session, ok := parsed.Payload["session"].(map[string]any); ok {
			parsed.SessionID = firstString(session, "id", "sessionId", "session_id")
		}
	}
	if diagnostics, ok := envelope["diagnostics"].([]any); ok {
		parsed.Diagnostics = diagnostics
	}
	if truncated, ok := envelope["truncated"].(bool); ok {
		parsed.Truncated = truncated
	}
	parsed.PayloadChars = int64Field(envelope, "payloadChars")
	parsed.Coalesced = int64Field(envelope, "coalesced")
	return parsed
}

func firstString(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := fields[key].(string); ok && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func int64Field(fields map[string]any, key string) int64 {
	switch value := fields[key].(type) {
	case json.Number:
		n, err := value.Int64()
		if err == nil {
			return n
		}
	case float64:
		return int64(value)
	case int64:
		return value
	case int:
		return int64(value)
	case string:
		n, err := strconv.ParseInt(value, 10, 64)
		if err == nil {
			return n
		}
	}
	return 0
}
