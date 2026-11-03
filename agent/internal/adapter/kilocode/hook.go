// Kilo Code 薄插件信封的解析与 HandleHook 编排。
// 契约见 docs/architecture/kilocode-adapter-hooks.md §3、§5、§7。
//
// 字段映射在 normalize.go；决策输出在 decision.go；spool 记录、覆盖缺口与策略
// 决定记录在 event.go；心跳在 state.go。
//
// 解析策略：Schema/Event/SessionID 等顶层必需字段保持严格；parts、attachments、
// permission、error、properties 使用容错解析——单个子字段类型不符只丢弃该子字段
// 并记录“路径 → JSON 类型”，不丢弃整条事件。

package kilocode

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	envelopeSchema = "axivow.kilocode.plugin/v1"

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
	Type string
	Text string
	Size int64
}

// attachmentSummary 是附件摘要的允许形状：只保留类型、数量、大小。
type attachmentSummary struct {
	Type  string
	Count int
	Size  int64
}

// permissionInfo 只保留 permission 白名单字段；metadata.mcpInput/commands 不解析。
type permissionInfo struct {
	ID       string
	Type     string
	Patterns []string
	Reply    string
}

// errorInfo 只允许 name / statusCode / retryable；response headers/body 不解析。
type errorInfo struct {
	Name       string
	StatusCode *int
	Retryable  *bool
}

// propertiesInfo 是总线事件属性的白名单子集；sessionID/messageID 等被忽略。
type propertiesInfo struct {
	Type      string
	File      string
	Name      string
	Arguments any
	Event     string
	Status    string
}

// HookEvent 是 Kilo 插件信封 axivow.kilocode.plugin/v1。结构不固定的载荷用
// json.RawMessage 承接；未知顶层字段只记录“字段名 → JSON 类型”，永不保留值。
type HookEvent struct {
	Schema        string          `json:"schema"`
	Event         string          `json:"event"`
	SessionID     string          `json:"session_id"`
	CallID        string          `json:"call_id"`
	Tool          string          `json:"tool"`
	Args          json.RawMessage `json:"args"`
	Output        json.RawMessage `json:"output"`
	Cwd           string          `json:"cwd"`
	Surface       string          `json:"surface"`
	PluginVersion string          `json:"plugin_version"`
	ObservedAt    string          `json:"observed_at"`
	Diagnostics   Diagnostics     `json:"diagnostics"`
	Agent         string          `json:"agent"`
	Model         string          `json:"model"`
	MessageID     string          `json:"message_id"`

	// 原始子结构只用于容错解析；ParseHookEvent 完成后清空，避免长期持有整段
	// message/parts/attachments 等对象。
	MessageRaw     json.RawMessage `json:"message"`
	PartsRaw       json.RawMessage `json:"parts"`
	AttachmentsRaw json.RawMessage `json:"attachments"`
	PermissionRaw  json.RawMessage `json:"permission"`
	ErrorRaw       json.RawMessage `json:"error"`
	PropertiesRaw  json.RawMessage `json:"properties"`

	// 容错解析后的白名单子集。
	Parts       []messagePart       `json:"-"`
	Attachments []attachmentSummary `json:"-"`
	Permission  *permissionInfo     `json:"-"`
	Error       *errorInfo          `json:"-"`
	Properties  *propertiesInfo     `json:"-"`

	// UnknownFields 只保存未知字段名到 JSON 类型的映射；TypeIssues 保存已知子结构
	// 中类型不符而被丢弃的子字段路径与 JSON 类型。两者都不保存原始值。
	UnknownFields map[string]string `json:"-"`
	TypeIssues    map[string]string `json:"-"`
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
// event 都返回错误；子结构类型不符不会导致整条事件失败，而是记录到 TypeIssues。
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
	e.parseSubstructures()
	return e, nil
}

// parseSubstructures 容错解析子结构并清空原始 RawMessage。类型不符的子字段只记录
// 路径与 JSON 类型，事件本身继续处理。
func (e *HookEvent) parseSubstructures() {
	issues := map[string]string{}
	e.Parts = parseMessageParts(e.PartsRaw, issues)
	e.Attachments = parseAttachments(e.AttachmentsRaw, issues)
	e.Permission = parsePermission(e.PermissionRaw, issues)
	e.Error = parseError(e.ErrorRaw, issues)
	e.Properties = parseProperties(e.PropertiesRaw, issues)
	if strings.TrimSpace(e.MessageID) == "" {
		e.MessageID = parseMessageID(e.MessageRaw, issues)
	}
	if len(issues) > 0 {
		e.TypeIssues = issues
	}
	// 只保留解析后的白名单子集，不再持有整段原始对象。
	e.MessageRaw = nil
	e.PartsRaw = nil
	e.AttachmentsRaw = nil
	e.PermissionRaw = nil
	e.ErrorRaw = nil
	e.PropertiesRaw = nil
}

func decodeRawObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, false
	}
	return object, true
}

func rawStringField(object map[string]json.RawMessage, key, path string, issues map[string]string) string {
	raw, ok := object[key]
	if !ok {
		return ""
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		issues[path] = jsonTypeName(raw)
		return ""
	}
	return value
}

func rawInt64Field(object map[string]json.RawMessage, key, path string, issues map[string]string) int64 {
	raw, ok := object[key]
	if !ok {
		return 0
	}
	if jsonTypeName(raw) != "number" {
		issues[path] = jsonTypeName(raw)
		return 0
	}
	var value json.Number
	if err := json.Unmarshal(raw, &value); err != nil {
		issues[path] = jsonTypeName(raw)
		return 0
	}
	number, err := value.Int64()
	if err != nil {
		issues[path] = "number"
		return 0
	}
	return number
}

func rawBoolField(object map[string]json.RawMessage, key, path string, issues map[string]string) *bool {
	raw, ok := object[key]
	if !ok {
		return nil
	}
	var value bool
	if err := json.Unmarshal(raw, &value); err != nil {
		issues[path] = jsonTypeName(raw)
		return nil
	}
	return &value
}

func parseMessageParts(raw json.RawMessage, issues map[string]string) []messagePart {
	if len(raw) == 0 || jsonTypeName(raw) == "null" {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		issues["parts"] = jsonTypeName(raw)
		return nil
	}
	parts := make([]messagePart, 0, len(items))
	for index, item := range items {
		prefix := fmt.Sprintf("parts[%d]", index)
		object, ok := decodeRawObject(item)
		if !ok {
			issues[prefix] = jsonTypeName(item)
			continue
		}
		parts = append(parts, messagePart{
			Type: rawStringField(object, "type", prefix+".type", issues),
			Text: rawStringField(object, "text", prefix+".text", issues),
			Size: rawInt64Field(object, "size", prefix+".size", issues),
		})
	}
	return parts
}

func parseAttachments(raw json.RawMessage, issues map[string]string) []attachmentSummary {
	if len(raw) == 0 || jsonTypeName(raw) == "null" {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		issues["attachments"] = jsonTypeName(raw)
		return nil
	}
	attachments := make([]attachmentSummary, 0, len(items))
	for index, item := range items {
		prefix := fmt.Sprintf("attachments[%d]", index)
		object, ok := decodeRawObject(item)
		if !ok {
			issues[prefix] = jsonTypeName(item)
			continue
		}
		attachments = append(attachments, attachmentSummary{
			Type:  rawStringField(object, "type", prefix+".type", issues),
			Count: int(rawInt64Field(object, "count", prefix+".count", issues)),
			Size:  rawInt64Field(object, "size", prefix+".size", issues),
		})
	}
	return attachments
}

func parsePermission(raw json.RawMessage, issues map[string]string) *permissionInfo {
	if len(raw) == 0 || jsonTypeName(raw) == "null" {
		return nil
	}
	object, ok := decodeRawObject(raw)
	if !ok {
		issues["permission"] = jsonTypeName(raw)
		return nil
	}
	permission := &permissionInfo{
		ID:    rawStringField(object, "id", "permission.id", issues),
		Type:  rawStringField(object, "type", "permission.type", issues),
		Reply: rawStringField(object, "reply", "permission.reply", issues),
	}
	if patternsRaw, exists := object["patterns"]; exists {
		var items []json.RawMessage
		if err := json.Unmarshal(patternsRaw, &items); err != nil {
			issues["permission.patterns"] = jsonTypeName(patternsRaw)
		} else {
			for index, item := range items {
				path := fmt.Sprintf("permission.patterns[%d]", index)
				var pattern string
				if err := json.Unmarshal(item, &pattern); err != nil {
					issues[path] = jsonTypeName(item)
					continue
				}
				permission.Patterns = append(permission.Patterns, pattern)
			}
		}
	}
	return permission
}

func parseError(raw json.RawMessage, issues map[string]string) *errorInfo {
	if len(raw) == 0 || jsonTypeName(raw) == "null" {
		return nil
	}
	object, ok := decodeRawObject(raw)
	if !ok {
		issues["error"] = jsonTypeName(raw)
		return nil
	}
	info := &errorInfo{Name: rawStringField(object, "name", "error.name", issues)}
	if statusRaw, exists := object["statusCode"]; exists {
		if jsonTypeName(statusRaw) != "number" {
			issues["error.statusCode"] = jsonTypeName(statusRaw)
		} else {
			var number json.Number
			if err := json.Unmarshal(statusRaw, &number); err != nil {
				issues["error.statusCode"] = jsonTypeName(statusRaw)
			} else if value, err := number.Int64(); err == nil {
				code := int(value)
				info.StatusCode = &code
			} else {
				issues["error.statusCode"] = "number"
			}
		}
	}
	info.Retryable = rawBoolField(object, "retryable", "error.retryable", issues)
	return info
}

func parseProperties(raw json.RawMessage, issues map[string]string) *propertiesInfo {
	if len(raw) == 0 || jsonTypeName(raw) == "null" {
		return nil
	}
	object, ok := decodeRawObject(raw)
	if !ok {
		issues["properties"] = jsonTypeName(raw)
		return nil
	}
	properties := &propertiesInfo{
		Type:  rawStringField(object, "type", "properties.type", issues),
		File:  rawStringField(object, "file", "properties.file", issues),
		Name:  rawStringField(object, "name", "properties.name", issues),
		Event: rawStringField(object, "event", "properties.event", issues),
	}
	if argumentsRaw, exists := object["arguments"]; exists {
		if value, ok := decodeJSONValue(argumentsRaw); ok {
			properties.Arguments = value
		} else {
			issues["properties.arguments"] = jsonTypeName(argumentsRaw)
		}
	}
	if statusRaw, exists := object["status"]; exists {
		if statusObject, ok := decodeRawObject(statusRaw); ok {
			properties.Status = rawStringField(statusObject, "type", "properties.status.type", issues)
		} else {
			issues["properties.status"] = jsonTypeName(statusRaw)
		}
	}
	return properties
}

func parseMessageID(raw json.RawMessage, issues map[string]string) string {
	if len(raw) == 0 || jsonTypeName(raw) == "null" {
		return ""
	}
	object, ok := decodeRawObject(raw)
	if !ok {
		issues["message"] = jsonTypeName(raw)
		return ""
	}
	return rawStringField(object, "id", "message.id", issues)
}

// HandleHook 读取一个 Kilo 插件信封、执行 DLP 与本地策略、记录 spool、刷新心跳
// 并向 stdout 写决策。解析失败或超过 1 MiB 时 fail-open：不输出决策、只写覆盖
// 缺口并返回 nil。该签名满足 integration.HookHandler。
func (a *Adapter) HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, instanceID string) error {
	policy := source.AsPolicyBundle()
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		recordCoverageGap(spoolPath, gapReasonOversize, gapDetailOversize, instanceID, coverageGapContext{})
		return nil
	}
	e, err := ParseHookEvent(data)
	if err != nil {
		recordCoverageGap(spoolPath, gapReasonUnparseable, gapDetailUnparseable, instanceID, coverageGapContext{})
		return nil
	}
	if !registeredEvents[e.Event] {
		// 未注册事件直接丢弃，只更新 dropped_events 计数。
		updateRuntimeHeartbeat(spoolPath, e, 1)
		return nil
	}

	normalized := normalize(e, instanceID)
	dlp := runtime.ScrubFieldsWithFor(policy.Sensitive.DetectorSet(), productID, normalized.Fields)
	normalized.Fields = dlp.Fields
	// 平台策略、内置运行时规则与 always-on 自保护在共享 ruleexec 中合并。
	// 只有 tool.execute.before 是已验证同步点；其他事件由 rulepack/ruleexec
	// 自动降级为 would_*，prepareDecision 也不会写出 deny。
	stateDir := ""
	if spoolPath != "" {
		stateDir = filepath.Dir(spoolPath)
	}
	rules := ruleexec.Evaluate(normalized, policy, ruleexec.Options{
		Matches:         dlp.Matches,
		SessionID:       normalized.NativeSessionID,
		StateDir:        stateDir,
		RulesUnverified: true,
		Now:             time.Now(),
	})
	decision := rules.Decision
	emitted, output, gap := prepareDecision(e, decision, dlp)

	observedID := ""
	if spoolPath != "" {
		observedID = recordHookEvent(spoolPath, e, normalized.NativeSessionID, policy, dlp, emitted, rules.Findings, rules.Coverage, instanceID)
		if gap != "" {
			context := coverageGapContext{
				SessionID:     normalized.NativeSessionID,
				SessionSource: sessionSourceFor(e),
				ToolName:      e.Tool,
				TargetEventID: observedID,
			}
			if gap == gapReasonAfterShapeSkipped {
				context.AfterShapeSkipped = e.Diagnostics.AfterShapeSkipped + 1
			}
			recordCoverageGap(spoolPath, gap, gapDetailFor(gap), instanceID, context)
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
