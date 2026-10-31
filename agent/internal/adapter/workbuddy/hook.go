// WorkBuddy command hook 的 stdin 事件解析、normalize 与字段表。
// 契约见 docs/architecture/workbuddy-adapter-hooks.md。

package workbuddy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// HookEvent 是 WorkBuddy command hook 的 stdin 信封。官方公共字段与
// CodeBuddy/Claude 同构；client/version/model/call_id 为社区实测的宿主附加字段。
type HookEvent struct {
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	PermissionMode string `json:"permission_mode"`
	GenerationID   string `json:"generation_id"`
	Client         string `json:"client"`
	HostVersion    string `json:"version"`
	Model          string `json:"model"`

	Prompt               string          `json:"prompt"`
	ToolName             string          `json:"tool_name"`
	ToolUseID            string          `json:"tool_use_id"`
	CallID               string          `json:"call_id"`
	ToolInput            json.RawMessage `json:"tool_input"`
	ToolResponse         json.RawMessage `json:"tool_response"`
	Source               string          `json:"source"`
	Reason               string          `json:"reason"`
	Trigger              string          `json:"trigger"`
	CustomInstructions   string          `json:"custom_instructions"`
	CompactSummary       string          `json:"compact_summary"`
	NotificationType     string          `json:"notification_type"`
	Message              string          `json:"message"`
	AgentID              string          `json:"agent_id"`
	AgentType            string          `json:"agent_type"`
	StopHookActive       *bool           `json:"stop_hook_active"`
	LastAssistantMessage string          `json:"last_assistant_message"`

	// Extra 保留未声明的顶层字段原值，未知字段不静默丢弃；normalize 不使用它。
	Extra map[string]json.RawMessage `json:"-"`
}

// hookEventFieldNames 是 HookEvent 已声明的 JSON 字段名集合，从 struct tag 派生，
// 避免字段表与 UnmarshalJSON 两处手工维护导致漂移。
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

// UnmarshalJSON 把未声明的顶层字段原样保留到 Extra。已知字段仍按 struct 声明
// 解析，未知字段既不报错也不丢弃。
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
		alias.Extra = all
	}
	*e = HookEvent(alias)
	return nil
}

// ParseHookEvent 解析 WorkBuddy 写给 command hook 的 stdin JSON。
func ParseHookEvent(data []byte) (HookEvent, error) {
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return HookEvent{}, fmt.Errorf("WorkBuddy Hook 输入不是有效 JSON: %w", err)
	}
	return e, nil
}

// KnownFieldNames 是 normalize 允许产出的字段全集，顺序即契约字段表顺序。
var KnownFieldNames = []string{
	"prompt", "tool_name", "tool_use_id", "call_id", "tool_input", "tool_response",
	"cwd", "permission_mode", "generation_id", "model", "client", "version",
	"source", "reason", "trigger", "custom_instructions", "compact_summary",
	"notification_type", "message", "agent_id", "agent_type",
	"stop_hook_active", "last_assistant_message",
}

// Normalize 把 WorkBuddy Hook 事件映射为共享 RuntimeEvent。字段集与
// KnownFieldNames 逐项一致；session_id/hook_event_name 映射为原生 ID/事件名，
// transcript_path 不读取内容也不进入 Fields。
func Normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	addString(fields, "prompt", e.Prompt)
	addString(fields, "tool_name", e.ToolName)
	addString(fields, "tool_use_id", e.ToolUseID)
	addString(fields, "call_id", e.CallID)
	addRaw(fields, "tool_input", e.ToolInput)
	addRaw(fields, "tool_response", e.ToolResponse)
	addString(fields, "cwd", e.Cwd)
	addString(fields, "permission_mode", e.PermissionMode)
	addString(fields, "generation_id", e.GenerationID)
	addString(fields, "model", e.Model)
	addString(fields, "client", e.Client)
	addString(fields, "version", e.HostVersion)
	addString(fields, "source", e.Source)
	addString(fields, "reason", e.Reason)
	addString(fields, "trigger", e.Trigger)
	addString(fields, "custom_instructions", e.CustomInstructions)
	addString(fields, "compact_summary", e.CompactSummary)
	addString(fields, "notification_type", e.NotificationType)
	addString(fields, "message", e.Message)
	addString(fields, "agent_id", e.AgentID)
	addString(fields, "agent_type", e.AgentType)
	if e.StopHookActive != nil {
		fields["stop_hook_active"] = *e.StopHookActive
	}
	addString(fields, "last_assistant_message", e.LastAssistantMessage)

	toolID := e.ToolUseID
	if toolID == "" {
		toolID = e.CallID
	}
	return adapter.RuntimeEvent{
		Product:         ProductID,
		AdapterVersion:  AdapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurfaceFor(string(ProductID))),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.AgentID,
		NativeToolID:    toolID,
		Fields:          fields,
	}
}

// addString 记录存在的非空标量字段；缺失与空串都不产生字段，
// 避免在覆盖声明里留下永远 not_observed 的伪字段。
func addString(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

// addRaw 仅在客户端实际发送了非空、非 null 值时记录。值按通用结构解析
// 以便 DLP 递归检查嵌套字符串；原始形状保留在事件 Raw 中。
func addRaw(fields map[string]any, key string, raw json.RawMessage) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return
	}
	fields[key] = decodeJSONValue(raw)
}

// decodeJSONValue 把 JSON 载荷解析为通用值，数字保留为 json.Number 以免精度丢失。
func decodeJSONValue(raw []byte) any {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return string(raw)
	}
	return v
}
