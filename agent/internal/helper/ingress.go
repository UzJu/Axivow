package helper

import (
	"encoding/json"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/antigravity"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 本文件把各产品的原生 Hook 信封归一化为 helper 可消费的字段。产品事件名和
// 会话 ID 的位置由各 adapter 的 stdin 契约决定：
//
//   - Claude Code / Codex / Cursor / Qoder / WorkBuddy / Hermes：hook_event_name
//   - OpenClaw / DeepSeek Harness：event_name
//   - Kilo Code：event
//   - Cline：hookName
//
// 事件名保留原样，不做大小写或别名猜测；未知/缺失事件名只产生覆盖缺口。

const (
	// coverageGapEventNameMissing 表示信封没有可识别的事件名。调用方必须记录
	// 覆盖缺口，不能把“未检查”当作“已放行”。
	coverageGapEventNameMissing = "event_name_missing"
	// coverageGapEnvelopeInvalid 表示载荷不是 JSON 对象。
	coverageGapEnvelopeInvalid = "envelope_unparseable"
)

// eventNameKeys 是各产品事件名字段，按优先级排列。同一信封出现多个时以靠前
// 的为准；值必须是非空字符串。
var eventNameKeys = []string{"hook_event_name", "event_name", "event", "hookName", "hook_name", "hookEventName"}

// topLevelSessionKeys 是顶层会话 ID 字段及回执来源标签。conversation_id 是
// Cursor 的原生会话键（Cursor 部分事件只带 conversation_id），保留在最后作为
// 兼容回退。
var topLevelSessionKeys = []struct{ key, source string }{
	{"session_id", "session_id"},
	{"sessionId", "sessionId"},
	{"taskId", "taskId"},
	{"run_id", "run_id"},
	{"conversation_id", "conversation_id"},
	{"conversationId", "conversationId"},
}

// nestedSessionKeys 是桥接信封里的会话 ID 位置。OpenClaw 的 sessionId 和
// DeepSeek Harness 的 session_id 都在 ctx 内。
var nestedSessionKeys = []struct{ container, key, source string }{
	{"ctx", "session_id", "ctx.session_id"},
	{"ctx", "sessionId", "ctx.sessionId"},
	{"event", "session_id", "event.session_id"},
	{"event", "sessionId", "event.sessionId"},
}

// knownProducts 只用于识别顶层 agent 字段是否真的是产品 ID，避免把 Kilo 的
// agent（模型/构建名）误当产品。
var knownProducts = map[string]bool{
	"claude-code":      true,
	"codex":            true,
	"cursor":           true,
	"kilocode":         true,
	"openclaw":         true,
	"qoder":            true,
	"qoder-cn":         true,
	"workbuddy":        true,
	"hermes":           true,
	"cline":            true,
	"deepseek-harness": true,
	"antigravity":      true,
}

// Envelope 是归一化后的 Hook 信封字段。Raw 指向原始对象，调用方需要产品
// 专属字段时继续读取，但不得据此假设未出现的字段为安全。
type Envelope struct {
	// Product 是信封中可推断的产品 ID；路由头/路径给出的产品仍是权威来源。
	// 无法从信封推断时为空，不以事件名反推。
	Product string
	// ProductField 记录产品推断依据，便于排障。
	ProductField string
	// EventName 是原生事件名，保持原样。
	EventName string
	// EventField 记录事件名来自哪个字段（如 hook_event_name、event_name）。
	EventField string
	// SessionID 是归一化后的原生会话 ID。
	SessionID string
	// SessionSource 记录会话 ID 的来源字段，写入回执供后端排障。
	SessionSource string
	// CoverageGap 非空表示信封缺少可识别的事件名，调用方必须记录覆盖缺口。
	CoverageGap string
	// Truncated 表示上游插件已截断信封（例如 Kilo 的紧凑信封）；本次分析
	// 不得声称检查了完整输入。
	Truncated bool
	// PayloadChars 是上游报告的被截断前字符数；0 表示未提供。
	PayloadChars int
	// Raw 是原始信封对象。
	Raw map[string]any
}

func hookSurface(product adapter.ProductID, envelope Envelope) string {
	if product == "antigravity" {
		return antigravity.HookSurface(stringValue(envelope.Raw["transcriptPath"]), stringValue(envelope.Raw["artifactDirectoryPath"]))
	}
	return runtime.DetectSurfaceFor(string(product))
}

// NormalizeEnvelope 解析一个产品信封。它永不 panic；缺少/空事件名返回
// CoverageGap 而不猜测事件类型。
func NormalizeEnvelope(raw map[string]any) Envelope {
	return NormalizeEnvelopeForProduct(raw, "")
}

// NormalizeEnvelopeForProduct resolves the envelope using the authoritative
// route/header product for session-ID precedence when known.
func NormalizeEnvelopeForProduct(raw map[string]any, product string) Envelope {
	env := Envelope{Raw: raw}
	env.EventName, env.EventField = firstStringField(raw, eventNameKeys)
	env.Product, env.ProductField = inferProduct(raw)
	sessionProduct := strings.TrimSpace(product)
	if sessionProduct == "" && env.ProductField != "conversation_id" {
		sessionProduct = env.Product
	}
	env.SessionID, env.SessionSource = resolveSessionForProduct(raw, sessionProduct)
	env.Truncated = boolValue(raw["truncated"])
	env.PayloadChars = intValue(raw["payloadChars"])
	if env.EventName == "" {
		env.CoverageGap = coverageGapEventNameMissing
	}
	return env
}

// normalizePayload 解析原始 JSON 载荷并归一化。调用方在记录覆盖缺口时使用
// 返回的 Envelope；第二个返回值是原始对象（解析失败时为 nil）。
func normalizePayload(payload []byte) (Envelope, map[string]any) {
	return normalizePayloadForProduct(payload, "")
}

func normalizePayloadForProduct(payload []byte, product string) (Envelope, map[string]any) {
	var raw map[string]any
	if err := json.Unmarshal(payload, &raw); err != nil || raw == nil {
		return Envelope{CoverageGap: coverageGapEnvelopeInvalid}, nil
	}
	return NormalizeEnvelopeForProduct(raw, product), raw
}

// firstStringField 返回第一个非空字符串字段及其字段名。
func firstStringField(raw map[string]any, keys []string) (string, string) {
	for _, key := range keys {
		if value := strings.TrimSpace(stringValue(raw[key])); value != "" {
			return value, key
		}
	}
	return "", ""
}

// resolveSession 按顶层优先、嵌套兜底的顺序解析会话 ID。
func resolveSession(raw map[string]any) (string, string) {
	return resolveSessionForProduct(raw, "")
}

// inferProduct 只使用信封中的明确产品字段或产品专属结构推断，绝不使用事件名
// 反推产品。路由头/路径仍是权威产品来源。
func inferProduct(raw map[string]any) (string, string) {
	for _, key := range []string{"agent_product", "product"} {
		if value := strings.TrimSpace(stringValue(raw[key])); value != "" {
			return value, key
		}
	}
	if value := strings.TrimSpace(stringValue(raw["agent"])); knownProducts[value] {
		return value, "agent"
	}
	switch schema := strings.TrimSpace(stringValue(raw["schema"])); {
	case strings.HasPrefix(schema, "axivow.openclaw.bridge/"):
		return "openclaw", "schema"
	case strings.HasPrefix(schema, "axivow.deepseek-harness.bridge/"):
		return "deepseek-harness", "schema"
	case strings.HasPrefix(schema, "axivow.kilocode.plugin/"):
		return "kilocode", "schema"
	}
	// 产品专属结构字段。
	if _, ok := raw["clineVersion"]; ok {
		return "cline", "clineVersion"
	}
	if value := strings.TrimSpace(stringValue(raw["hookName"])); value != "" {
		return "cline", "hookName"
	}
	if value := strings.TrimSpace(stringValue(raw["cursor_version"])); value != "" {
		return "cursor", "cursor_version"
	}
	if _, ok := raw["conversation_id"]; ok {
		return "cursor", "conversation_id"
	}
	if value := strings.TrimSpace(stringValue(raw["harness_version"])); value != "" {
		return "deepseek-harness", "harness_version"
	}
	// Hermes 是唯一带顶层 extra 对象的产品；其余共享 hook_event_name 的产品
	// 无法仅凭信封区分，保持 Product 为空，由路由决定。
	if extra, ok := raw["extra"].(map[string]any); ok && extra != nil {
		return "hermes", "extra"
	}
	return "", ""
}

// recordEnvelopeCoverageGap 把事件名缺失等信封问题写入覆盖缺口。它只记录一次，
// 由请求入口调用；决策函数本身遇到同类问题只拒绝，不重复写入。
func recordEnvelopeCoverageGap(opts Options, product, instanceID string, env Envelope) {
	if env.CoverageGap == "" {
		return
	}
	detail := "Hook 信封缺少可识别的事件名，本次未执行同步 AI 研判与策略判定"
	if env.CoverageGap == coverageGapEnvelopeInvalid {
		detail = "Hook 信封不是 JSON 对象，本次未执行同步 AI 研判与策略判定"
	}
	recordDegradedGap(opts, adapter.ProductID(product), env.EventName, env.SessionID, instanceID, env.CoverageGap, detail)
}

func boolValue(value any) bool {
	typed, ok := value.(bool)
	return ok && typed
}

func intValue(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	case int64:
		return int(typed)
	default:
		return 0
	}
}
