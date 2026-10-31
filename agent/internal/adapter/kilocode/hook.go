// Kilo Code 薄插件信封的解析、normalize、策略决策与 stdout 决策输出。
// 契约见 docs/architecture/kilocode-adapter-hooks.md §3、§4、§6。
//
// 本文件只处理进程内插件发来的 axivow.kilocode.plugin/v1 信封；spool 记录、
// 覆盖缺口与策略决定记录在同包的 event.go，心跳在同包的 state.go。

package kilocode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	envelopeSchema = "axivow.kilocode.plugin/v1"
	decisionSchema = "axivow.kilocode.decision/v1"

	// maxHookInput 是信封大小上限；超过即拒绝解析并写覆盖缺口。
	maxHookInput = 1 << 20
	// maxFieldBytes 是 prompt / tool_response 的字节上限（32 KiB）。
	maxFieldBytes = 32 << 10
	// maxPermissionPatterns 与 maxPermissionPatternBytes 限制权限 pattern 的
	// 数量与单项长度，避免 metadata 通过 patterns 变相回传正文。
	maxPermissionPatterns     = 16
	maxPermissionPatternBytes = 256

	// defaultSurface 用于信封未提供 surface 时；插件只能做启发式判断。
	defaultSurface = "cli"
)

// 契约 §5 冻结的 Axivow 注册名。
const (
	eventPluginLoaded       = "plugin.loaded"
	eventChatMessage        = "chat.message"
	eventToolBefore         = "tool.execute.before"
	eventToolAfter          = "tool.execute.after"
	eventCommandBefore      = "command.execute.before"
	eventCompacting         = "experimental.session.compacting"
	eventSessionCreated     = "event.session.created"
	eventSessionStatus      = "event.session.status"
	eventSessionError       = "event.session.error"
	eventSessionCompacted   = "event.session.compacted"
	eventPermissionAsked    = "event.permission.asked"
	eventPermissionReplied  = "event.permission.replied"
	eventFileEdited         = "event.file.edited"
	eventFileWatcherUpdated = "event.file.watcher.updated"
	eventCommandExecuted    = "event.command.executed"
)

// registeredEvents 与 runtime 目录中的 kilocode 事件逐字一致。未注册事件只计数
// 到 dropped_events，不写 spool。
var registeredEvents = map[string]bool{
	eventPluginLoaded:       true,
	eventChatMessage:        true,
	eventToolBefore:         true,
	eventToolAfter:          true,
	eventCommandBefore:      true,
	eventCompacting:         true,
	eventSessionCreated:     true,
	eventSessionStatus:      true,
	eventSessionError:       true,
	eventSessionCompacted:   true,
	eventPermissionAsked:    true,
	eventPermissionReplied:  true,
	eventFileEdited:         true,
	eventFileWatcherUpdated: true,
	eventCommandExecuted:    true,
}

var (
	errOversizeHookInput    = errors.New("Kilo 信封超过 1 MiB 上限")
	errUnparseableHookEvent = errors.New("Kilo 信封无法解析")
)

// Diagnostics 是插件自报的计数，不得包含内容；未声明的诊断字段被忽略。
type Diagnostics struct {
	ObserveDropped    int `json:"observe_dropped"`
	FallbackFailures  int `json:"fallback_failures"`
	DroppedEvents     int `json:"dropped_events"`
	AfterShapeSkipped int `json:"after_shape_skipped"`
}

// messagePart 只保留 parts 中允许读取的字段：文本与大小。url/正文/路径等
// 一律不解析，避免 data URL 或附件内容进入内存与事件记录。
type messagePart struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Size int64  `json:"size"`
}

// attachmentSummary 是附件摘要的允许形状：只保留类型、数量、大小。
type attachmentSummary struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
	Size  int64  `json:"size"`
}

// permissionEnvelope 只解析 permission 白名单字段；metadata.mcpInput /
// metadata.commands 完全不进入结构体，解析后即丢弃。
type permissionEnvelope struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Patterns []string `json:"patterns"`
	Reply    string   `json:"reply"`
}

// errorEnvelope 只允许 name / statusCode / retryable；response headers/body
// 不解析，避免错误响应体中的凭据进入事件记录。
type errorEnvelope struct {
	Name       string `json:"name"`
	StatusCode *int   `json:"statusCode"`
	Retryable  *bool  `json:"retryable"`
}

// propertiesEnvelope 是总线事件属性的白名单子集；sessionID/messageID 等
// 白名单外键被忽略，session 身份只取信封顶层 session_id。
type propertiesEnvelope struct {
	Type      string `json:"type"`
	File      string `json:"file"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Event     string `json:"event"`
	Info      struct {
		ID        string `json:"id"`
		Directory string `json:"directory"`
		Title     string `json:"title"`
	} `json:"info"`
	Status struct {
		Type string `json:"type"`
	} `json:"status"`
}

// HookEvent 是 Kilo 插件信封 axivow.kilocode.plugin/v1。结构不固定的载荷用
// json.RawMessage 承接；未知顶层字段只记录“字段名 → JSON 类型”，永不保留值。
type HookEvent struct {
	Schema        string              `json:"schema"`
	Event         string              `json:"event"`
	SessionID     string              `json:"session_id"`
	CallID        string              `json:"call_id"`
	Tool          string              `json:"tool"`
	Args          json.RawMessage     `json:"args"`
	Output        json.RawMessage     `json:"output"`
	Cwd           string              `json:"cwd"`
	Surface       string              `json:"surface"`
	PluginVersion string              `json:"plugin_version"`
	ObservedAt    string              `json:"observed_at"`
	Diagnostics   Diagnostics         `json:"diagnostics"`
	Message       json.RawMessage     `json:"message"`
	Parts         []messagePart       `json:"parts"`
	Attachments   []attachmentSummary `json:"attachments"`
	Agent         string              `json:"agent"`
	Model         string              `json:"model"`
	MessageID     string              `json:"message_id"`
	Permission    *permissionEnvelope `json:"permission"`
	Error         *errorEnvelope      `json:"error"`
	Properties    *propertiesEnvelope `json:"properties"`

	// UnknownFields 只保存未知字段名到 JSON 类型的映射，不保存原始值。
	UnknownFields map[string]string `json:"-"`
}

// hookEventFieldNames 从 struct tag 派生已声明字段，避免字段表与 UnmarshalJSON
// 两处手工维护导致漂移。
var hookEventFieldNames = func() map[string]bool {
	t := reflect.TypeOf(HookEvent{})
	names := make(map[string]bool, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			names[name] = true
		}
	}
	return names
}()

// UnmarshalJSON 记录未知顶层字段的类型，不保留其值。未知字段不得影响决策。
func (e *HookEvent) UnmarshalJSON(data []byte) error {
	type hookEventAlias HookEvent
	var alias hookEventAlias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	for name := range hookEventFieldNames {
		delete(all, name)
	}
	if len(all) > 0 {
		alias.UnknownFields = make(map[string]string, len(all))
		for name, raw := range all {
			alias.UnknownFields[name] = jsonTypeName(raw)
		}
	}
	*e = HookEvent(alias)
	return nil
}

// jsonTypeName 只返回 JSON 类型名，绝不返回原始值（可能是凭据或附件正文）。
func jsonTypeName(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "null"
	}
	switch trimmed[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "bool"
	case 'n':
		return "null"
	default:
		return "number"
	}
}

// ParseHookEvent 解析一个插件信封。超过 1 MiB、非法 JSON、schema 不匹配或缺少
// event 都返回错误；调用方必须保持 stdout 为空并只写覆盖缺口。
func ParseHookEvent(data []byte) (HookEvent, error) {
	if len(data) > maxHookInput {
		return HookEvent{}, errOversizeHookInput
	}
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return HookEvent{}, fmt.Errorf("%w: 不是有效 JSON", errUnparseableHookEvent)
	}
	if e.Schema != envelopeSchema {
		return HookEvent{}, fmt.Errorf("%w: schema 与契约不一致", errUnparseableHookEvent)
	}
	if strings.TrimSpace(e.Event) == "" {
		return HookEvent{}, fmt.Errorf("%w: 缺少 event", errUnparseableHookEvent)
	}
	return e, nil
}

// normalize 把信封映射为共享 RuntimeEvent。字段集必须与
// runtime.KnownFieldNamesFor("kilocode") 逐项一致；session_id/event/call_id/tool
// 映射为原生 ID/事件名，不作为普通字段重复上报。
func normalize(e HookEvent, _ string) adapter.RuntimeEvent {
	surface := surfaceOf(e.Surface)
	fields := map[string]any{}
	addStringField(fields, "cwd", e.Cwd)

	switch e.Event {
	case eventPluginLoaded:
		addStringField(fields, "plugin_version", e.PluginVersion)
		addStringField(fields, "surface", surface)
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
		addStringField(fields, "message_id", messageID(e))
		addAttachments(fields, e.Attachments, e.Parts)
	case eventCommandBefore:
		if args, ok := decodeObject(e.Args); ok {
			addStringField(fields, "command", stringValue(args["command"]))
			addValueField(fields, "arguments", args["arguments"])
		}
	case eventSessionCreated, eventSessionStatus, eventSessionCompacted:
		addStringField(fields, "bus_event", busEventName(e.Event))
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
			addStringField(fields, "arguments", e.Properties.Arguments)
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
		NativeSessionID:     e.SessionID,
		NativeToolID:        e.CallID,
		Fields:              fields,
	}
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

func addErrorField(fields map[string]any, e *errorEnvelope) {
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

func messageID(e HookEvent) string {
	if e.MessageID != "" {
		return e.MessageID
	}
	var message struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(e.Message, &message)
	return message.ID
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

// HandleHook 读取一个 Kilo 插件信封、执行 DLP 与本地策略、记录 spool、刷新心跳
// 并向 stdout 写决策。解析失败或超过 1 MiB 时 fail-open：不输出决策、只写覆盖
// 缺口并返回 nil。该签名满足 integration.HookHandler。
func (a *Adapter) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.Policy, spoolPath, instanceID string) error {
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		recordCoverageGap(spoolPath, gapReasonOversize, gapDetailOversize, instanceID)
		return nil
	}
	e, err := ParseHookEvent(data)
	if err != nil {
		recordCoverageGap(spoolPath, gapReasonUnparseable, gapDetailUnparseable, instanceID)
		return nil
	}
	if !registeredEvents[e.Event] {
		// 未注册事件直接丢弃，只更新 dropped_events 计数。
		updateRuntimeHeartbeat(spoolPath, e, 1)
		return nil
	}

	normalized := normalize(e, instanceID)
	dlp := runtime.ScrubFieldsWithFor(policy.DetectorSet(), productID, normalized.Fields)
	normalized.Fields = dlp.Fields
	decision := runtime.Decide(policy, normalized, dlp.Matches)
	emitted, output, gap := prepareDecision(e, decision, dlp)

	if spoolPath != "" {
		recordHookEvent(spoolPath, e, policy, dlp, emitted, instanceID)
		if gap != "" {
			recordCoverageGap(spoolPath, gap, gapDetailFor(gap), instanceID)
		}
	}
	updateRuntimeHeartbeat(spoolPath, e, 0)

	if output == nil {
		return nil
	}
	return writeDecision(stdout, *output)
}

// observedAt 使用插件本地时钟；无法解析时退回本机时间，不丢弃事件。
func observedAt(e HookEvent) time.Time {
	if parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(e.ObservedAt)); err == nil {
		return parsed.UTC()
	}
	return time.Now().UTC()
}
