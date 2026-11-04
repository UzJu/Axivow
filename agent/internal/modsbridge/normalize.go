package modsbridge

import (
	"bytes"
	"encoding/json"
	"path/filepath"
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
	Identity     Identity
	Diagnostics  []any
	Truncated    bool
	PayloadChars int64
	Coalesced    int64
	Valid        bool
}

// Identity 是 Mods 插件在 Claude Code 进程内观察到的生产进程身份。插件以
// 用户身份运行，守护进程以 root/LocalSystem 运行，因此桥接不能用自己的
// uid/home 代替。Present=false 表示信封没有 identity 块（旧版插件），调用方
// 只能按 legacy 处理，不能把守护进程身份当成用户身份。Home/OSUserID 为空且
// 对应的 Invalid=false 表示插件尝试过但未能观察，调用方应记录覆盖缺口。
type Identity struct {
	Present         bool
	Home            string
	HomeInvalid     bool
	OSUserID        string
	OSUserIDInvalid bool
}

const (
	// MaxHomePathChars 限制信封中的 home 路径长度（与常见 PATH_MAX 对齐）。
	MaxHomePathChars = 4096
	// maxOSUserIDChars 限制 uid/SID 长度，避免不可信信封写入超长标识。
	maxOSUserIDChars = 64
)

// parseIdentity 解析信封的 identity 块。只做格式校验；实例 ID 由 Agent 用与
// Hook 路径相同的 adapter.InstanceID(home) 推导，不从信封接受。
func parseIdentity(envelope map[string]any) Identity {
	raw, exists := envelope["identity"]
	if !exists {
		return Identity{}
	}
	// identity 键存在但形状不对时仍视为新信封：插件明确尝试上报身份，调用方
	// 应记录覆盖缺口，而不是退回 legacy 守护进程身份。
	block, ok := raw.(map[string]any)
	if !ok || block == nil {
		return Identity{Present: true}
	}
	identity := Identity{Present: true}
	if raw, ok := block["home"].(string); ok {
		home := strings.TrimSpace(raw)
		switch {
		case home == "":
			// 插件明确报告未能读取 home；保持空值，由调用方记录缺口。
		case len(home) > MaxHomePathChars || strings.ContainsRune(home, 0) || !filepath.IsAbs(home):
			identity.HomeInvalid = true
		default:
			identity.Home = filepath.Clean(home)
		}
	}
	rawUID, hasUID := block["os_user_id"].(string)
	if !hasUID {
		rawUID, hasUID = block["osUserId"].(string)
	}
	if hasUID {
		identity = withOSUserID(identity, rawUID)
	}
	return identity
}

func withOSUserID(identity Identity, raw string) Identity {
	value := strings.TrimSpace(raw)
	if validIdentityValue(value) {
		identity.OSUserID = value
	} else {
		identity.OSUserIDInvalid = true
	}
	return identity
}

func validIdentityValue(value string) bool {
	if value == "" || len(value) > maxOSUserIDChars {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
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
	parsed.Identity = parseIdentity(envelope)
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
