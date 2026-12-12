// Hermes shell hook 的事件解析与标准化：把 Hermes 写入 stdin 的 hook 信封映射
// 为共享 adapter.RuntimeEvent。字段表、会话回退、原生 ID 与运行表面规则见
// docs/architecture/hermes-adapter-hooks.md §4。
//
// 本文件不写 spool、不决定 FailClosed 退出码（Task 5 负责）：normalize 只产出
// 未脱敏的 Fields 与原生标识，调用方必须先经 runtime.ScrubFieldsWithFor 脱敏，
// 再把脱敏后的原始载荷写入 RuntimeEvent.Raw。

package hermes

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 事件名与派生常量。只有 pre_tool_call 是已验证的同步控制点。
const (
	eventPreToolCall   = "pre_tool_call"
	eventSubagentStart = "subagent_start"
	eventSubagentStop  = "subagent_stop"

	toolTerminal = "terminal"

	// 会话来源标记，与 runtime.EventRecord.SessionSource 的取值对应。
	sessionSourcePayload   = "payload.session_id"
	sessionSourceParent    = "payload.extra.parent_session_id"
	sessionSourceSynthetic = "synthetic"

	surfaceGateway = "gateway"
)

// messagingPlatforms 是 extra.platform 中代表网关/消息平台（而非终端）的取值。
// 契约 §1 的列表只是示例；大小写归一后比较，未列出的取值不作为 gateway 证据。
var messagingPlatforms = map[string]bool{
	"gateway":  true,
	"telegram": true,
	"discord":  true,
	"slack":    true,
	"signal":   true,
	"whatsapp": true,
}

// HookEvent 是 Hermes shell hook 的 stdin 信封。顶层字段对所有事件一致；
// 事件专属字段全部位于 Extra。tool_input 结构因工具而异，用 json.RawMessage
// 保留原始值。
//
// Profile 是 Hermes 0.22.5 新增的顶层字段（R10），进入 Fields/DLP，但不进入
// KnownFieldNamesFor。更高版本新增的未知顶层字段不进入结构体，由 payload 原样
// 保留，不会因未声明而静默丢弃。
type HookEvent struct {
	HookEventName string          `json:"hook_event_name"`
	ToolName      string          `json:"tool_name"`
	ToolInput     json.RawMessage `json:"tool_input"`
	SessionID     string          `json:"session_id"`
	Cwd           string          `json:"cwd"`
	Profile       string          `json:"profile"`
	Extra         map[string]any  `json:"extra"`

	// raw 是解析时的原始顶层 JSON（未脱敏），包含 struct 未声明的字段。
	raw []byte
}

// UnmarshalJSON 保留原始载荷，使未知顶层字段不因结构体缺少对应字段而丢失。
// 已知字段仍按 struct 声明解析；未知字段既不报错也不丢弃。extra 使用
// json.Decoder.UseNumber 解码，避免大整数被 float64 静默改写。
func (e *HookEvent) UnmarshalJSON(data []byte) error {
	type hookEventAlias HookEvent
	var alias hookEventAlias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawFields); err != nil {
		return err
	}
	if extraRaw, ok := rawFields["extra"]; ok {
		extra, err := decodeJSONObject(extraRaw)
		if err != nil {
			return fmt.Errorf("Hermes Hook 的 extra 必须是 JSON 对象: %w", err)
		}
		alias.Extra = extra
	}
	alias.raw = append([]byte(nil), data...)
	*e = HookEvent(alias)
	return nil
}

// payload 返回解析时的原始顶层 JSON（未脱敏）。调用方必须先脱敏再写入
// RuntimeEvent.Raw 或 spool，不得直接写入日志、指标标签或错误信息。
func (e HookEvent) payload() []byte {
	return append([]byte(nil), e.raw...)
}

// parseHookEvent 解析 Hermes 写给 shell hook 的 stdin JSON。顶层必须是 JSON
// 对象；解析失败时返回 error，调用方必须保持 stdout 为空（契约 §6 fail-open）。
func parseHookEvent(data []byte) (HookEvent, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return HookEvent{}, errors.New("Hermes Hook 输入必须是 JSON 对象")
	}
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return HookEvent{}, fmt.Errorf("Hermes Hook 输入不是有效 JSON: %w", err)
	}
	return e, nil
}

// extraFieldMap 是 extra 键到 Fields 键的固定映射。顺序无意义。
//
// R2：extra.result 映射为 tool_result；R5：conversation_history、is_first_turn、
// assistant_response 进入 Fields/DLP，但不进入 KnownFieldNamesFor。未列出的键
// （middleware_trace、tool_call_history、parent_turn_id 等）只保留在 Raw，
// 不转发内容，也不发明字段名。
var extraFieldMap = []struct{ source, target string }{
	{"task_id", "task_id"},
	{"turn_id", "turn_id"},
	{"tool_call_id", "tool_call_id"},
	{"api_request_id", "api_request_id"},
	{"result", "tool_result"},
	{"duration_ms", "duration_ms"},
	{"status", "status"},
	{"error_type", "error_type"},
	{"error_message", "error_message"},
	{"user_message", "prompt"},
	{"assistant_response", "response"},
	{"conversation_history", "conversation_history"},
	{"is_first_turn", "is_first_turn"},
	{"model", "model"},
	{"platform", "platform"},
	{"sender_id", "sender_id"},
	{"parent_session_id", "parent_session_id"},
	{"child_session_id", "child_session_id"},
	{"child_role", "child_role"},
	{"child_goal", "child_goal"},
	{"child_summary", "child_summary"},
	{"child_status", "child_status"},
	{"completed", "completed"},
	{"failed", "failed"},
	{"interrupted", "interrupted"},
	{"turn_exit_reason", "turn_exit_reason"},
	{"coding", "coding"},
	{"attempt", "attempt"},
	{"final_response", "final_response"},
	{"changed_paths", "changed_paths"},
}

// normalize 把 Hermes Hook 事件映射为共享 RuntimeEvent。字段集与契约 §4 的
// KnownFieldNamesFor("hermes") 一致；session_id/hook_event_name 映射为原生
// ID/事件名。instanceID 只用于完全缺失会话证据时生成 synthetic 会话 ID。
//
// tool_input 不是 JSON 对象时按原始值写入 Fields（供观察），调用方据此不得
// 输出 modify；字段级覆盖由 Task 5 的 HandleHook 追加 CoverageUnknown 记录。
//
// NativeSchemaVersion 留空：Hermes 没有 hook schema 版本，采用行为式增量兼容
// （契约 §1）。Raw 由调用方用脱敏后的原始载荷填充（契约 §4.1）。
func normalize(e HookEvent, instanceID string) adapter.RuntimeEvent {
	fields := make(map[string]any)
	addStringField(fields, "tool_name", e.ToolName)
	addStringField(fields, "cwd", e.Cwd)
	addStringField(fields, "profile", e.Profile)
	if slices.Contains(managedEvents, e.HookEventName) {
		addToolInputField(fields, e.ToolInput)
		addDerivedCommand(fields, e.ToolName)
		mapExtraFields(fields, e.Extra)
	} else {
		normalizeExtendedFields(e, fields)
	}

	sessionID, _ := sessionIdentity(e)
	if sessionID == "" {
		sessionID = syntheticSessionID(instanceID)
	}
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		AdapterVersion:  adapterVersion,
		Surface:         eventSurface(e),
		NativeEventName: e.HookEventName,
		NativeSessionID: sessionID,
		NativeAgentID:   nativeAgentID(e),
		NativeToolID:    extraString(e.Extra, "tool_call_id"),
		Fields:          fields,
	}
}

// sessionIdentity 按契约 §4.1 回退会话身份：顶层 session_id → extra.
// parent_session_id → synthetic。返回空字符串与 "synthetic" 时调用方负责生成
// hermes-<instanceID>-<unixnano>，因为该签名不接收实例 ID。
func sessionIdentity(e HookEvent) (string, string) {
	if e.SessionID != "" {
		return e.SessionID, sessionSourcePayload
	}
	if parent := extraString(e.Extra, "parent_session_id"); parent != "" {
		return parent, sessionSourceParent
	}
	return "", sessionSourceSynthetic
}

// syntheticSessionIDs 缓存每个实例在本进程内的 synthetic 会话 ID。同一 hook
// 进程内的多次 normalize 必须使用同一个会话 ID，不能按调用时间拆成多个会话。
var (
	syntheticSessionMu  sync.Mutex
	syntheticSessionIDs = map[string]string{}
)

// syntheticSessionID 生成并缓存进程内稳定的 synthetic 会话 ID，不跨会话合并。
func syntheticSessionID(instanceID string) string {
	syntheticSessionMu.Lock()
	defer syntheticSessionMu.Unlock()
	if id, ok := syntheticSessionIDs[instanceID]; ok {
		return id
	}
	id := fmt.Sprintf("hermes-%s-%d", instanceID, time.Now().UnixNano())
	syntheticSessionIDs[instanceID] = id
	return id
}

// nativeAgentID 只在子 agent 事件上映射 child_session_id；其他事件不猜测
// agent 身份。
func nativeAgentID(e HookEvent) string {
	switch e.HookEventName {
	case eventSubagentStart, eventSubagentStop:
		return extraString(e.Extra, "child_session_id")
	default:
		return ""
	}
}

// eventSurface 用 extra.platform 判定网关表面；没有 messaging 平台证据时按
// runtime.DetectSurfaceFor("hermes") 的已验证表面规则（cli 或 unknown）。
func eventSurface(e HookEvent) adapter.Surface {
	if messagingPlatforms[strings.ToLower(strings.TrimSpace(extraString(e.Extra, "platform")))] {
		return adapter.Surface(surfaceGateway)
	}
	return adapter.Surface(runtime.DetectSurfaceFor(productID))
}

// addStringField 只记录非空标量，避免在覆盖声明里留下永远 not_observed 的
// 伪字段。
func addStringField(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

// addToolInputField 记录客户端实际发送的非 null tool_input。JSON 对象以外的
// 值按原始值保留（不强行改写成对象），供观察与 DLP；redact 路径会拒绝改写。
// 数字以 json.Number 保留，modify 回写 Hermes 时不会丢失大整数精度。
func addToolInputField(fields map[string]any, raw json.RawMessage) {
	value, err := decodeJSONValue(raw)
	if err != nil {
		// 未解析的原始值仍由 Raw 保留；不凭猜测生成字段。
		return
	}
	if value != nil {
		fields["tool_input"] = value
	}
}

// decodeJSONValue 把 JSON 载荷解析为通用值，数字保留为 json.Number 以免精度
// 丢失（大整数 offset、时间戳、外部 ID 在 modify 回写时不得被改写成 float64）。
// JSON null 返回 (nil, nil)。
func decodeJSONValue(raw []byte) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}

// decodeJSONObject 把 JSON 对象解析为 map[string]any，数字保留为 json.Number。
// JSON null 返回 (nil, nil)；非对象值返回错误。
func decodeJSONObject(raw []byte) (map[string]any, error) {
	value, err := decodeJSONValue(raw)
	if err != nil || value == nil {
		return nil, err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("值不是 JSON 对象")
	}
	return object, nil
}

// addDerivedCommand 在 tool_name == "terminal" 且 tool_input.command 为字符串
// 时写入 command（R2b）。tool_input 非对象或 command 非字符串时不派生。
func addDerivedCommand(fields map[string]any, toolName string) {
	if toolName != toolTerminal {
		return
	}
	input, ok := fields["tool_input"].(map[string]any)
	if !ok {
		return
	}
	if command, ok := input["command"].(string); ok {
		fields["command"] = command
	}
}

// mapExtraFields 按固定映射把 extra 值写入 Fields。存在且非 null 即保留，
// 包括 false 与 0；缺失与 null 不产生字段。
func mapExtraFields(fields map[string]any, extra map[string]any) {
	for _, mapping := range extraFieldMap {
		value, ok := extra[mapping.source]
		if !ok || value == nil {
			continue
		}
		fields[mapping.target] = value
	}
}

// extraString 读取 extra 中字符串类型的值；缺失或类型不符时返回空串。
func extraString(extra map[string]any, key string) string {
	value, _ := extra[key].(string)
	return value
}
