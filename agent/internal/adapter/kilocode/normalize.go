// Kilo Code 信封到共享 RuntimeEvent 的字段映射。
// 契约见 docs/architecture/kilocode-adapter-hooks.md §6.1；normalize 产生的字段
// 必须与 runtime.KnownFieldNamesFor("kilocode") 逐项一致。
//
// 只读取白名单字段：附件正文/data URL/路径、permission.metadata、error.response
// 等一律不进入内存，也不进入事件记录。

package kilocode

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	// surfaceSourceField 标记 surface 来自插件启发式回退（信封未提供）。
	surfaceSourceField = "_axivow_surface_source"
	// typeIssuesField 记录已知子结构中类型不符而被丢弃的子字段路径与 JSON 类型。
	typeIssuesField = "_axivow_type_issues"
)

// normalize 把信封映射为共享 RuntimeEvent。session_id/event/call_id/tool 映射为
// 原生 ID/事件名，不作为普通字段重复上报。
func normalize(e HookEvent, instanceID string) adapter.RuntimeEvent {
	surface := surfaceOf(e.Surface)
	sessionID, sessionSource := sessionIdentity(e.SessionID, instanceID)
	fields := map[string]any{}
	addStringField(fields, "cwd", e.Cwd)
	// surface 对每个事件都写入，避免 DLP 覆盖把 surface 标成 not_observed。
	addStringField(fields, "surface", surface)
	if strings.TrimSpace(e.Surface) == "" {
		fields[surfaceSourceField] = "plugin_heuristic"
	}
	if len(e.TypeIssues) > 0 {
		issues := make(map[string]any, len(e.TypeIssues))
		for path, kind := range e.TypeIssues {
			issues[path] = kind
		}
		fields[typeIssuesField] = issues
	}

	switch e.Event {
	case eventPluginLoaded:
		addStringField(fields, "plugin_version", e.PluginVersion)
	case eventToolBefore:
		addStringField(fields, "tool_name", e.Tool)
		addDecodedField(fields, "tool_input", e.Args)
		addStringField(fields, "tool_use_id", e.CallID)
	case eventToolAfter:
		addStringField(fields, "tool_name", e.Tool)
		addDecodedField(fields, "tool_input", e.Args)
		addToolResponse(fields, e.Output)
		addStringField(fields, "tool_use_id", e.CallID)
	case eventChatMessage:
		addPrompt(fields, e.Parts)
		addStringField(fields, "agent", e.Agent)
		addStringField(fields, "model", e.Model)
		addStringField(fields, "message_id", e.MessageID)
		addAttachments(fields, e.Attachments, e.Parts)
	case eventCommandBefore:
		if args, ok := decodeObject(e.Args); ok {
			addStringField(fields, "command", stringValue(args["command"]))
			addValueField(fields, "arguments", args["arguments"])
		}
	case eventSessionCreated, eventSessionStatus, eventSessionCompacted:
		addStringField(fields, "bus_event", busEventName(e.Event))
		if e.Event == eventSessionStatus && e.Properties != nil {
			addStringField(fields, "status", e.Properties.Status)
		}
	case eventSessionError:
		addStringField(fields, "bus_event", busEventName(e.Event))
		addErrorField(fields, e.Error)
	case eventPermissionAsked:
		addStringField(fields, "bus_event", busEventName(e.Event))
		if e.Permission != nil {
			addStringField(fields, "permission_type", e.Permission.Type)
			if patterns := normalizePatterns(e.Permission.Patterns); len(patterns) > 0 {
				fields["permission_patterns"] = patterns
			}
		}
	case eventPermissionReplied:
		addStringField(fields, "bus_event", busEventName(e.Event))
		if e.Permission != nil {
			addStringField(fields, "permission_reply", e.Permission.Reply)
		}
	case eventFileEdited, eventFileWatcherUpdated:
		addStringField(fields, "bus_event", busEventName(e.Event))
		if e.Properties != nil {
			addStringField(fields, "file_path", e.Properties.File)
		}
	case eventCommandExecuted:
		addStringField(fields, "bus_event", busEventName(e.Event))
		if e.Properties != nil {
			addStringField(fields, "command", e.Properties.Name)
			addValueField(fields, "arguments", e.Properties.Arguments)
		}
	case eventCompacting:
		// 只保留 session id 与原生事件名，无白名单字段。
	}

	return adapter.RuntimeEvent{
		Product:             adapter.ProductID(productID),
		ProductVersion:      e.PluginVersion,
		AdapterVersion:      adapterVersion,
		Surface:             adapter.Surface(surface),
		NativeEventName:     e.Event,
		NativeSchemaVersion: e.Schema,
		NativeSessionID:     sessionID,
		SessionSource:       sessionSource,
		NativeToolID:        e.CallID,
		Fields:              fields,
	}
}

// sessionIdentity 优先使用原生 session_id；缺失时用 instanceID 派生稳定 synthetic
// 标识，保证同一安装内的无 session 事件仍可归组，且不会跨实例合并。
func sessionIdentity(sessionID, instanceID string) (string, string) {
	if trimmed := strings.TrimSpace(sessionID); trimmed != "" {
		return trimmed, "native"
	}
	base := strings.TrimSpace(instanceID)
	if base == "" {
		base = productID
	}
	sum := sha256.Sum256([]byte(base + "|kilocode-synthetic"))
	return "synthetic-" + hex.EncodeToString(sum[:8]), "synthetic"
}

// surfaceOf 使用信封自报的 surface；缺失时按契约回退为 cli。
func surfaceOf(surface string) string {
	trimmed := strings.TrimSpace(surface)
	if trimmed == "" {
		return defaultSurface
	}
	return trimmed
}

// busEventName 把 Axivow 事件名去掉 event. 前缀，得到原生总线类型。
func busEventName(event string) string {
	return strings.TrimPrefix(event, "event.")
}

func addStringField(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

func addValueField(fields map[string]any, key string, value any) {
	if value != nil {
		fields[key] = value
	}
}

// decodeJSONValue 把 JSON 载荷解析为通用值，数字保留 json.Number 以免精度丢失。
func decodeJSONValue(raw []byte) (any, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return nil, false
	}
	return value, value != nil
}

func decodeObject(raw []byte) (map[string]any, bool) {
	value, ok := decodeJSONValue(raw)
	if !ok {
		return nil, false
	}
	object, ok := value.(map[string]any)
	return object, ok
}

func addDecodedField(fields map[string]any, key string, raw json.RawMessage) {
	if value, ok := decodeJSONValue(raw); ok {
		fields[key] = value
	}
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

// addPrompt 只拼接 text parts，最多 32 KiB；截断后显式标记，避免被当作完整内容。
func addPrompt(fields map[string]any, parts []messagePart) {
	texts := make([]string, 0, len(parts))
	for _, part := range parts {
		if !strings.EqualFold(part.Type, "text") || part.Text == "" {
			continue
		}
		texts = append(texts, part.Text)
	}
	if len(texts) == 0 {
		return
	}
	prompt := strings.Join(texts, "\n")
	if len(prompt) > maxFieldBytes {
		prompt = prefixString(prompt, maxFieldBytes)
		fields[promptTruncatedField] = true
	}
	fields["prompt"] = prompt
}

// addAttachments 只保留附件类型、数量、大小。显式 attachments 优先；缺失时从
// 非文本 parts 聚合，仍不读取 url/正文/路径/哈希。
func addAttachments(fields map[string]any, attachments []attachmentSummary, parts []messagePart) {
	summaries := make([]any, 0, len(attachments))
	if len(attachments) > 0 {
		for _, attachment := range attachments {
			kind := strings.TrimSpace(attachment.Type)
			if kind == "" {
				kind = "file"
			}
			summaries = append(summaries, map[string]any{
				"type": kind, "count": attachment.Count, "size": attachment.Size,
			})
		}
	} else {
		type aggregate struct {
			count int
			size  int64
		}
		order := make([]string, 0, len(parts))
		groups := make(map[string]*aggregate, len(parts))
		for _, part := range parts {
			if strings.EqualFold(part.Type, "text") {
				continue
			}
			kind := strings.TrimSpace(part.Type)
			if kind == "" {
				continue
			}
			group := groups[kind]
			if group == nil {
				group = &aggregate{}
				groups[kind] = group
				order = append(order, kind)
			}
			group.count++
			group.size += part.Size
		}
		for _, kind := range order {
			summaries = append(summaries, map[string]any{
				"type": kind, "count": groups[kind].count, "size": groups[kind].size,
			})
		}
	}
	if len(summaries) > 0 {
		fields["attachments"] = summaries
	}
}

// addToolResponse 记录工具输出；MCP 原始 {content,...} 只保留 content 的
// 类型/数量/大小。超过 32 KiB 的字段截断为前缀并显式标记。
func addToolResponse(fields map[string]any, raw json.RawMessage) {
	value, ok := decodeJSONValue(raw)
	if !ok {
		return
	}
	if summary, isMCP := summarizeMCPContent(value); isMCP {
		value = summary
	}
	capFieldValue(fields, "tool_response", value)
}

// summarizeMCPContent 识别 MCP 原始 {content:[...]} 形状。含 title/output/metadata
// 的对象不是 MCP 形状，交给普通处理。
func summarizeMCPContent(value any) (any, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	for _, key := range []string{"title", "output", "metadata"} {
		if _, exists := object[key]; exists {
			return nil, false
		}
	}
	content, ok := object["content"].([]any)
	if !ok {
		return nil, false
	}
	type aggregate struct {
		count int
		size  int64
	}
	order := make([]string, 0, len(content))
	groups := make(map[string]*aggregate, len(content))
	for _, item := range content {
		kind := "unknown"
		var size int64
		if entry, ok := item.(map[string]any); ok {
			if name, ok := entry["type"].(string); ok && name != "" {
				kind = name
			}
			size = int64Value(entry["size"])
		}
		group := groups[kind]
		if group == nil {
			group = &aggregate{}
			groups[kind] = group
			order = append(order, kind)
		}
		group.count++
		group.size += size
	}
	summarized := make([]any, 0, len(order))
	for _, kind := range order {
		summarized = append(summarized, map[string]any{
			"type": kind, "count": groups[kind].count, "size": groups[kind].size,
		})
	}
	return map[string]any{"content": summarized}, true
}

func int64Value(value any) int64 {
	switch typed := value.(type) {
	case json.Number:
		number, _ := typed.Int64()
		return number
	case int:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	default:
		return 0
	}
}

// capFieldValue 在字段超过 32 KiB 时替换为 UTF-8 安全的前缀字符串。
func capFieldValue(fields map[string]any, key string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		return
	}
	if len(data) <= maxFieldBytes {
		fields[key] = value
		return
	}
	fields[key] = prefixString(string(data), maxFieldBytes)
	fields[truncatedField] = true
}

// normalizePatterns 去重、截断并按契约上限收敛权限 pattern。
func normalizePatterns(patterns []string) []any {
	out := make([]any, 0, len(patterns))
	seen := make(map[string]bool, len(patterns))
	for _, pattern := range patterns {
		pattern = prefixString(strings.TrimSpace(pattern), maxPermissionPatternBytes)
		if pattern == "" || seen[pattern] {
			continue
		}
		seen[pattern] = true
		out = append(out, pattern)
		if len(out) >= maxPermissionPatterns {
			break
		}
	}
	return out
}

func addErrorField(fields map[string]any, e *errorInfo) {
	if e == nil {
		return
	}
	out := map[string]any{}
	if e.Name != "" {
		out["name"] = e.Name
	}
	if e.StatusCode != nil {
		out["statusCode"] = *e.StatusCode
	}
	if e.Retryable != nil {
		out["retryable"] = *e.Retryable
	}
	if len(out) > 0 {
		fields["error"] = out
	}
}

// prefixString 截取 s 的前 limit 字节，且不切断 UTF-8 字符。
func prefixString(s string, limit int) string {
	if len(s) <= limit || limit <= 0 {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
