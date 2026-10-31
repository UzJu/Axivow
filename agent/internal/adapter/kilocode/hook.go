// Kilo Code 薄插件信封的解析与 HandleHook 编排。
// 契约见 docs/architecture/kilocode-adapter-hooks.md §3、§5、§7。
//
// 字段映射在 normalize.go；决策输出在 decision.go；spool 记录、覆盖缺口与策略
// 决定记录在 event.go；心跳在 state.go。

package kilocode

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"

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
