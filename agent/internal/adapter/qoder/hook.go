// Qoder CLI Hook 的事件处理入口、解析、normalize 与 stdout 决策输出。
// 契约见 docs/architecture/qoder-adapter-hooks.md。
//
// 关键约束：
//   - stdout 只允许一个合法 JSON 对象或完全为空；PreToolUse 上的非法输出会被
//     Qoder 自身 fail-closed 拒绝并误拦工具，因此日志一律不得写 stdout；
//   - 顶层 decision 只使用 "deny"（"block" 能通过 schema 校验但不会阻断）；
//   - 每个 hookSpecificOutput 都必须带 hookEventName。
package qoder

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 同步控制点事件名。
const (
	eventPreToolUse        = "PreToolUse"
	eventPermissionRequest = "PermissionRequest"
	eventUserPromptSubmit  = "UserPromptSubmit"
)

const maxHookInput = 1 << 20

const (
	gapReasonOversize    = "oversize_hook_input"
	gapReasonUnparseable = "unparseable_hook_input"
)

const (
	reasonDenyFallback   = "策略拒绝，无附加原因"
	reasonPromptFallback = "策略阻止，无附加原因"
)

// HookEvent 是 Qoder command hook 的 stdin 信封。字段按契约 §4 声明；结构因
// 工具而异的值用 json.RawMessage 保留原始形状。transcript_path 与
// agent_transcript_path 只作路径证据，不读取文件内容。
type HookEvent struct {
	// 公共字段
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	Model          string `json:"model"`
	PermissionMode string `json:"permission_mode"`
	AgentID        string `json:"agent_id"`
	AgentType      string `json:"agent_type"`
	// 会话与工具事件
	Source                string          `json:"source"`
	Reason                string          `json:"reason"`
	Prompt                string          `json:"prompt"`
	ToolName              string          `json:"tool_name"`
	ToolUseID             string          `json:"tool_use_id"`
	ToolInput             json.RawMessage `json:"tool_input"`
	ToolResponse          json.RawMessage `json:"tool_response"`
	MCPContext            json.RawMessage `json:"mcp_context"`
	OriginalRequestName   string          `json:"original_request_name"`
	PermissionSuggestions json.RawMessage `json:"permission_suggestions"`
	DenialReason          string          `json:"denial_reason"`
	Error                 json.RawMessage `json:"error"`
	ErrorType             string          `json:"error_type"`
	ErrorDetails          json.RawMessage `json:"error_details"`
	IsInterrupt           *bool           `json:"is_interrupt"`
	StopHookActive        *bool           `json:"stop_hook_active"`
	LastAssistantMessage  string          `json:"last_assistant_message"`
	AgentTranscriptPath   string          `json:"agent_transcript_path"`
	// 上下文压缩与配置
	Trigger            string `json:"trigger"`
	CustomInstructions string `json:"custom_instructions"`
	CompactSummary     string `json:"compact_summary"`
	FilePath           string `json:"file_path"`
	// 通知与 MCP elicitation
	NotificationType string          `json:"notification_type"`
	Message          string          `json:"message"`
	Title            string          `json:"title"`
	Details          json.RawMessage `json:"details"`
	MCPServerName    string          `json:"mcp_server_name"`
	Action           json.RawMessage `json:"action"`
	Content          json.RawMessage `json:"content"`
	Mode             string          `json:"mode"`
	URL              string          `json:"url"`
	ElicitationID    string          `json:"elicitation_id"`
	RequestedSchema  json.RawMessage `json:"requested_schema"`
	// Extra 保留未声明的顶层字段原值；未知字段不静默丢弃。
	Extra map[string]json.RawMessage `json:"-"`
}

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

// UnmarshalJSON 把未声明的顶层字段原样保留到 Extra。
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

type preToolUseOutput struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
	} `json:"hookSpecificOutput"`
}

type promptSubmitOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

type permissionRequestOutput struct {
	HookSpecificOutput struct {
		HookEventName string `json:"hookEventName"`
		Decision      struct {
			Behavior string `json:"behavior"`
			Message  string `json:"message,omitempty"`
		} `json:"decision"`
	} `json:"hookSpecificOutput"`
}

func parseHookEvent(data []byte) (HookEvent, error) {
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return HookEvent{}, fmt.Errorf("Qoder Hook 输入不是有效 JSON: %w", err)
	}
	return e, nil
}

// HandleHook 读取一个 Qoder Hook 事件、本地评估策略、向 stdout 写决策，并把
// 脱敏事件与策略决定追加到 spoolPath（为空时不写）。诊断错误返回 error，此时
// stdout 保持为空。
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string, v Variant) error {
	policy := source.AsPolicyBundle()
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		err := errors.New("Qoder Hook 输入超过 1 MiB 上限")
		recordCoverageGap(spoolPath, gapReasonOversize, err, agentInstanceID, v)
		return err
	}
	e, err := parseHookEvent(data)
	if err != nil {
		recordCoverageGap(spoolPath, gapReasonUnparseable, err, agentInstanceID, v)
		return err
	}
	normalized := normalize(e, v)
	dlp := runtime.ScrubFieldsWithFor(policy.Sensitive.DetectorSet(), v.id(), normalized.Fields)
	normalized.Fields = dlp.Fields
	// Always-on self-protection runs on every sync hook; the AI judgment path
	// is applied by the per-user helper after this deterministic output.
	decision, _ := runtime.SynchronousDecision(normalized, false)
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, policy, dlp, decision, agentInstanceID, v)
	}
	return writeDecision(stdout, e, decision)
}

// normalize 把 Qoder Hook 事件映射为共享 RuntimeEvent。字段集与契约 §4.3 的
// KnownFieldNamesFor 逐项一致；session_id/hook_event_name 映射为原生 ID/事件名，
// transcript_path 不读取内容也不进入 Fields。
func normalize(e HookEvent, v Variant) adapter.RuntimeEvent {
	fields := map[string]any{}
	addStringField(fields, "prompt", e.Prompt)
	addStringField(fields, "tool_name", e.ToolName)
	addStringField(fields, "tool_use_id", e.ToolUseID)
	addRawField(fields, "tool_input", e.ToolInput)
	addRawField(fields, "tool_response", e.ToolResponse)
	addRawField(fields, "mcp_context", e.MCPContext)
	addStringField(fields, "original_request_name", e.OriginalRequestName)
	addRawField(fields, "permission_suggestions", e.PermissionSuggestions)
	addRawField(fields, "error", e.Error)
	addStringField(fields, "error_type", e.ErrorType)
	addRawField(fields, "error_details", e.ErrorDetails)
	if e.IsInterrupt != nil {
		fields["is_interrupt"] = *e.IsInterrupt
	}
	reason := e.Reason
	if reason == "" {
		reason = e.DenialReason
	}
	addStringField(fields, "reason", reason)
	if e.StopHookActive != nil {
		fields["stop_hook_active"] = *e.StopHookActive
	}
	addStringField(fields, "last_assistant_message", e.LastAssistantMessage)
	addStringField(fields, "source", e.Source)
	addStringField(fields, "file_path", e.FilePath)
	addStringField(fields, "trigger", e.Trigger)
	addStringField(fields, "custom_instructions", e.CustomInstructions)
	addStringField(fields, "compact_summary", e.CompactSummary)
	addStringField(fields, "notification_type", e.NotificationType)
	addStringField(fields, "message", e.Message)
	addStringField(fields, "title", e.Title)
	addRawField(fields, "details", e.Details)
	addStringField(fields, "mcp_server_name", e.MCPServerName)
	addRawField(fields, "action", e.Action)
	addRawField(fields, "content", e.Content)
	addStringField(fields, "mode", e.Mode)
	addStringField(fields, "url", e.URL)
	addStringField(fields, "elicitation_id", e.ElicitationID)
	addRawField(fields, "requested_schema", e.RequestedSchema)
	addStringField(fields, "agent_id", e.AgentID)
	addStringField(fields, "agent_type", e.AgentType)
	addStringField(fields, "cwd", e.Cwd)
	addStringField(fields, "model", e.Model)
	addStringField(fields, "permission_mode", e.PermissionMode)
	return adapter.RuntimeEvent{
		Product:         v.ProductID,
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurfaceFor(v.id())),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.AgentID,
		NativeToolID:    e.ToolUseID,
		Fields:          fields,
	}
}

func addStringField(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

func addRawField(fields map[string]any, key string, raw json.RawMessage) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return
	}
	fields[key] = decodeJSONValue(raw)
}

func decodeJSONValue(raw []byte) any {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return string(raw)
	}
	return v
}

// writeDecision 把本地决策写回 stdout。放行时输出为空。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	switch e.HookEventName {
	case eventPreToolUse:
		return writePreToolUseDecision(w, e, d)
	case eventPermissionRequest:
		return writePermissionRequestDecision(w, e, d)
	case eventUserPromptSubmit:
		return writePromptSubmitDecision(w, d)
	default:
		// 其余事件只观察：PostToolUse/Stop 等的阻断能力不由 Axivow 使用。
		return nil
	}
}

func writePreToolUseDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		return nil
	}
	return json.NewEncoder(w).Encode(preToolUseDeny(e.HookEventName, runtime.BrandReason(orFallback(d.Reason, reasonDenyFallback))))
}

func preToolUseDeny(eventName, reason string) preToolUseOutput {
	out := preToolUseOutput{}
	out.HookSpecificOutput.HookEventName = eventName
	out.HookSpecificOutput.PermissionDecision = "deny"
	out.HookSpecificOutput.PermissionDecisionReason = reason
	return out
}

func orFallback(reason, fallback string) string {
	if reason != "" {
		return reason
	}
	return fallback
}

func writePermissionRequestDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		return nil
	}
	out := permissionRequestOutput{}
	out.HookSpecificOutput.HookEventName = e.HookEventName
	out.HookSpecificOutput.Decision.Behavior = "deny"
	out.HookSpecificOutput.Decision.Message = runtime.BrandReason(d.Reason)
	return json.NewEncoder(w).Encode(out)
}

// writePromptSubmitDecision 在策略 deny 时阻断用户输入。Qoder 的顶层 decision
// 只认 deny；block 不会阻断。
func writePromptSubmitDecision(w io.Writer, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		return nil
	}
	return json.NewEncoder(w).Encode(promptSubmitOutput{
		Decision: "deny",
		Reason:   runtime.BrandReason(orFallback(d.Reason, reasonPromptFallback)),
	})
}

// JudgeDeny encodes a contextual-judgment deny using Qoder's native output.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{Action: runtime.ActionDeny, Reason: reason})
	return out.Bytes()
}
