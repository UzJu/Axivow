// Cursor Hook 事件的 stdin 解析、normalize 与 stdout 决策输出。
// 契约见 docs/architecture/cursor-adapter-hooks.md §3–§5。
//
// HandleHook、spool 记录与会话去重由同包的 event.go 承担；本文件只负责把
// Cursor command hook 的输入信封转换为共享 RuntimeEvent，并按事件写回决策。

package cursor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 官方事件名（契约 §2）。事件名保持 Cursor 的 camelCase，不与其他产品互译。
const (
	eventSessionStart         = "sessionStart"
	eventSessionEnd           = "sessionEnd"
	eventPreToolUse           = "preToolUse"
	eventPostToolUse          = "postToolUse"
	eventPostToolUseFailure   = "postToolUseFailure"
	eventSubagentStart        = "subagentStart"
	eventSubagentStop         = "subagentStop"
	eventBeforeShellExecution = "beforeShellExecution"
	eventAfterShellExecution  = "afterShellExecution"
	eventBeforeMCPExecution   = "beforeMCPExecution"
	eventAfterMCPExecution    = "afterMCPExecution"
	eventBeforeReadFile       = "beforeReadFile"
	eventAfterFileEdit        = "afterFileEdit"
	eventBeforeSubmitPrompt   = "beforeSubmitPrompt"
	eventPreCompact           = "preCompact"
	eventStop                 = "stop"
	eventAfterAgentResponse   = "afterAgentResponse"
	eventAfterAgentThought    = "afterAgentThought"
	eventBeforeTabFileRead    = "beforeTabFileRead"
	eventAfterTabFileEdit     = "afterTabFileEdit"
	eventWorkspaceOpen        = "workspaceOpen"
)

// toolShell 是 Cursor 内置 Shell 工具名；其 tool_input.command 必须是 string。
const toolShell = "Shell"

// UTF-8 BOM 可能出现在 Windows 客户端写出的 stdin 前。
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// 无法安全改写时写回 stdout 的原因。脱敏降级必须显式 deny，不能静默放行。
const (
	reasonRedactMissingTool  = "无法安全改写工具输入：缺少 tool_name"
	reasonRedactShellCommand = "无法安全改写工具输入：Shell 的 command 缺失或不是字符串"
	reasonRedactNonObject    = "无法安全改写工具输入：tool_input 必须是 JSON 对象"
	reasonRedactIncomplete   = "无法安全改写工具输入：updated_input 缺少原 tool_input 的字段"
	reasonRedactSerialize    = "无法安全改写工具输入：脱敏后的 tool_input 无法序列化"
	// 策略没有附加原因时的兜底文案：golden 要求 deny/block 必须带 user_message。
	reasonDenyFallback   = "策略拒绝，无附加原因"
	reasonPromptFallback = "策略阻止，无附加原因"
)

// HookEvent 是 Cursor command hook 的 stdin 信封。字段按契约 §4 声明；
// tool_input/tool_output/edits 等结构因事件而异，用 json.RawMessage 保留原始值。
// transcript_path/agent_transcript_path 只作路径证据，不读取文件内容；
// user_email 不采集、不记录。
type HookEvent struct {
	// 公共字段（契约 §4.1）
	ConversationID string          `json:"conversation_id"`
	GenerationID   string          `json:"generation_id"`
	Model          string          `json:"model"`
	ModelID        string          `json:"model_id"`
	ModelParams    json.RawMessage `json:"model_params"`
	HookEventName  string          `json:"hook_event_name"`
	CursorVersion  string          `json:"cursor_version"`
	WorkspaceRoots []string        `json:"workspace_roots"`
	UserEmail      string          `json:"user_email"`
	TranscriptPath string          `json:"transcript_path"`
	SessionID      string          `json:"session_id"`

	// 事件附加字段（契约 §4.2）
	IsBackgroundAgent    *bool           `json:"is_background_agent"`
	ComposerMode         string          `json:"composer_mode"`
	Reason               string          `json:"reason"`
	DurationMS           *json.Number    `json:"duration_ms"`
	FinalStatus          string          `json:"final_status"`
	ErrorMessage         string          `json:"error_message"`
	ToolName             string          `json:"tool_name"`
	ToolInput            json.RawMessage `json:"tool_input"`
	ToolOutput           json.RawMessage `json:"tool_output"`
	ToolUseID            string          `json:"tool_use_id"`
	ToolCallID           string          `json:"tool_call_id"`
	Cwd                  string          `json:"cwd"`
	AgentMessage         string          `json:"agent_message"`
	Duration             *json.Number    `json:"duration"`
	FailureType          string          `json:"failure_type"`
	IsInterrupt          *bool           `json:"is_interrupt"`
	SubagentID           string          `json:"subagent_id"`
	SubagentType         string          `json:"subagent_type"`
	Task                 string          `json:"task"`
	ParentConversationID string          `json:"parent_conversation_id"`
	SubagentModel        string          `json:"subagent_model"`
	IsParallelWorker     *bool           `json:"is_parallel_worker"`
	GitBranch            string          `json:"git_branch"`
	Status               string          `json:"status"`
	Description          string          `json:"description"`
	Summary              string          `json:"summary"`
	MessageCount         *json.Number    `json:"message_count"`
	ToolCallCount        *json.Number    `json:"tool_call_count"`
	LoopCount            *json.Number    `json:"loop_count"`
	ModifiedFiles        []string        `json:"modified_files"`
	AgentTranscriptPath  string          `json:"agent_transcript_path"`
	Command              string          `json:"command"`
	Sandbox              *bool           `json:"sandbox"`
	Output               string          `json:"output"`
	MCPServerName        string          `json:"mcp_server_name"`
	URL                  string          `json:"url"`
	MCPServerURL         string          `json:"mcp_server_url"`
	ResultJSON           json.RawMessage `json:"result_json"`
	FilePath             string          `json:"file_path"`
	Content              string          `json:"content"`
	Attachments          json.RawMessage `json:"attachments"`
	Edits                json.RawMessage `json:"edits"`
	Prompt               string          `json:"prompt"`
	Trigger              string          `json:"trigger"`
	ContextUsagePercent  *json.Number    `json:"context_usage_percent"`
	ContextTokens        *json.Number    `json:"context_tokens"`
	ContextWindowSize    *json.Number    `json:"context_window_size"`
	MessagesToCompact    *json.Number    `json:"messages_to_compact"`
	IsFirstCompaction    *bool           `json:"is_first_compaction"`
	Text                 string          `json:"text"`

	// Extra 保留未声明的顶层字段原值，未知字段不静默丢弃。normalize 不使用它；
	// 原始 JSON 仍由 Task 5 脱敏后写入 RuntimeEvent.Raw。
	Extra map[string]json.RawMessage `json:"-"`
}

// hookEventFieldNames 从 struct tag 派生已声明的 JSON 字段名，避免字段表与
// UnmarshalJSON 两处手工维护导致漂移。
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

// parseHookEvent 解析 Cursor 写给 command hook 的 stdin JSON。先剥离 UTF-8 BOM；
// 解析失败时返回 error，调用方必须保持 stdout 为空。
func parseHookEvent(data []byte) (HookEvent, error) {
	data = bytes.TrimPrefix(data, utf8BOM)
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return HookEvent{}, fmt.Errorf("Cursor Hook 输入不是有效 JSON: %w", err)
	}
	return e, nil
}

// permissionOutput 是权限类事件（preToolUse、subagentStart、
// beforeShellExecution、beforeMCPExecution、beforeReadFile、beforeTabFileRead）
// 的 stdout 结构。不声明 agent_message：契约 §5.3 明确不输出。
type permissionOutput struct {
	Permission   string          `json:"permission,omitempty"`
	UserMessage  string          `json:"user_message,omitempty"`
	UpdatedInput json.RawMessage `json:"updated_input,omitempty"`
}

// promptSubmitOutput 是 beforeSubmitPrompt 的 stdout 结构：只能整条阻止。
type promptSubmitOutput struct {
	Continue    bool   `json:"continue"`
	UserMessage string `json:"user_message,omitempty"`
}

// sessionIdentity 返回原生 session id 及其来源。conversation_id 跨轮稳定，
// 优先使用；只有 3.2.16+ 才出现、可缺失的 session_id 作为回退。
func sessionIdentity(e HookEvent) (string, string) {
	if e.ConversationID != "" {
		return e.ConversationID, "conversation_id"
	}
	if e.SessionID != "" {
		return e.SessionID, "session_id"
	}
	return "", ""
}

// normalize 把 Cursor Hook 事件映射为共享 RuntimeEvent。Fields 与契约 §4.2
// 逐事件映射，并与 KnownFieldNamesFor("cursor")（契约 §4.4）完全一致；
// 原生 ID、事件名、cursor_version 和路径证据不进入 Fields。
func normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	addStringField(fields, "generation_id", e.GenerationID)
	addStringField(fields, "model", e.Model)
	addStringField(fields, "model_id", e.ModelID)
	addRawField(fields, "model_params", e.ModelParams)
	addStringsField(fields, "workspace_roots", e.WorkspaceRoots)

	switch e.HookEventName {
	case eventSessionStart:
		addBoolField(fields, "is_background_agent", e.IsBackgroundAgent)
		addStringField(fields, "composer_mode", e.ComposerMode)

	case eventSessionEnd:
		addStringField(fields, "reason", e.Reason)
		addNumberField(fields, "duration_ms", e.DurationMS)
		addBoolField(fields, "is_background_agent", e.IsBackgroundAgent)
		addStringField(fields, "final_status", e.FinalStatus)
		addStringField(fields, "error_message", e.ErrorMessage)

	case eventPreToolUse:
		addStringField(fields, "tool_name", e.ToolName)
		addRawField(fields, "tool_input", e.ToolInput)
		addStringField(fields, "cwd", e.Cwd)
		addStringField(fields, "agent_message", e.AgentMessage)

	case eventPostToolUse:
		addStringField(fields, "tool_name", e.ToolName)
		addRawField(fields, "tool_input", e.ToolInput)
		addRawField(fields, "tool_output", e.ToolOutput)
		addStringField(fields, "cwd", e.Cwd)
		addNumberField(fields, "duration", e.Duration)

	case eventPostToolUseFailure:
		addStringField(fields, "tool_name", e.ToolName)
		addRawField(fields, "tool_input", e.ToolInput)
		addStringField(fields, "cwd", e.Cwd)
		addStringField(fields, "error_message", e.ErrorMessage)
		addStringField(fields, "failure_type", e.FailureType)
		addNumberField(fields, "duration", e.Duration)
		addBoolField(fields, "is_interrupt", e.IsInterrupt)

	case eventSubagentStart:
		addStringField(fields, "subagent_type", e.SubagentType)
		addStringField(fields, "task", e.Task)
		addStringField(fields, "parent_conversation_id", e.ParentConversationID)
		addStringField(fields, "subagent_model", e.SubagentModel)
		addBoolField(fields, "is_parallel_worker", e.IsParallelWorker)
		addStringField(fields, "git_branch", e.GitBranch)

	case eventSubagentStop:
		addStringField(fields, "subagent_type", e.SubagentType)
		addStringField(fields, "status", e.Status)
		addStringField(fields, "task", e.Task)
		addStringField(fields, "description", e.Description)
		addStringField(fields, "summary", e.Summary)
		addNumberField(fields, "duration_ms", e.DurationMS)
		addNumberField(fields, "message_count", e.MessageCount)
		addNumberField(fields, "tool_call_count", e.ToolCallCount)
		addNumberField(fields, "loop_count", e.LoopCount)
		addStringsField(fields, "modified_files", e.ModifiedFiles)

	case eventBeforeShellExecution:
		addStringField(fields, "command", e.Command)
		addStringField(fields, "cwd", e.Cwd)
		addBoolField(fields, "sandbox", e.Sandbox)

	case eventAfterShellExecution:
		addStringField(fields, "command", e.Command)
		addStringField(fields, "output", e.Output)
		addNumberField(fields, "duration", e.Duration)
		addBoolField(fields, "sandbox", e.Sandbox)

	case eventBeforeMCPExecution:
		addStringField(fields, "tool_name", e.ToolName)
		addRawField(fields, "tool_input", e.ToolInput)
		addStringField(fields, "mcp_server_name", e.MCPServerName)
		addStringField(fields, "url", e.URL)
		addStringField(fields, "mcp_server_url", e.MCPServerURL)
		addStringField(fields, "command", e.Command)

	case eventAfterMCPExecution:
		addStringField(fields, "tool_name", e.ToolName)
		addRawField(fields, "tool_input", e.ToolInput)
		addStringField(fields, "mcp_server_name", e.MCPServerName)
		addStringField(fields, "mcp_server_url", e.MCPServerURL)
		addRawField(fields, "result_json", e.ResultJSON)
		addNumberField(fields, "duration", e.Duration)

	case eventBeforeReadFile:
		addStringField(fields, "file_path", e.FilePath)
		addStringField(fields, "content", e.Content)
		addRawField(fields, "attachments", e.Attachments)

	case eventAfterFileEdit:
		addStringField(fields, "file_path", e.FilePath)
		addRawField(fields, "edits", e.Edits)

	case eventBeforeSubmitPrompt:
		addStringField(fields, "prompt", e.Prompt)
		addRawField(fields, "attachments", e.Attachments)

	case eventPreCompact:
		addStringField(fields, "trigger", e.Trigger)
		addNumberField(fields, "context_usage_percent", e.ContextUsagePercent)
		addNumberField(fields, "context_tokens", e.ContextTokens)
		addNumberField(fields, "context_window_size", e.ContextWindowSize)
		addNumberField(fields, "message_count", e.MessageCount)
		addNumberField(fields, "messages_to_compact", e.MessagesToCompact)
		addBoolField(fields, "is_first_compaction", e.IsFirstCompaction)

	case eventStop:
		addStringField(fields, "status", e.Status)
		addNumberField(fields, "loop_count", e.LoopCount)

	case eventAfterAgentResponse:
		addStringField(fields, "text", e.Text)

	case eventAfterAgentThought:
		addStringField(fields, "text", e.Text)
		addNumberField(fields, "duration_ms", e.DurationMS)

	case eventBeforeTabFileRead:
		addStringField(fields, "file_path", e.FilePath)
		addStringField(fields, "content", e.Content)

	case eventAfterTabFileEdit:
		addStringField(fields, "file_path", e.FilePath)
		addRawField(fields, "edits", e.Edits)

	case eventWorkspaceOpen:
		// 只有公共字段 workspace_roots；没有 conversation_id/session_id。
	}

	sessionID, _ := sessionIdentity(e)
	toolID := e.ToolUseID
	if toolID == "" {
		toolID = e.ToolCallID
	}
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		ProductVersion:  e.CursorVersion,
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurfaceFor(productID)),
		NativeEventName: e.HookEventName,
		NativeSessionID: sessionID,
		NativeAgentID:   e.SubagentID,
		NativeToolID:    toolID,
		Fields:          fields,
	}
}

// addStringField 记录存在的非空标量字段；缺失、空串与 null 都不产生字段，
// 避免在覆盖声明里留下永远 not_observed 的伪字段。
func addStringField(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

// addBoolField 用指针区分“缺失/null”与显式的 false。
func addBoolField(fields map[string]any, key string, value *bool) {
	if value != nil {
		fields[key] = *value
	}
}

// addNumberField 用指针区分“缺失/null”与显式的 0。
func addNumberField(fields map[string]any, key string, value *json.Number) {
	if value != nil {
		fields[key] = *value
	}
}

// addStringsField 保留显式空数组，缺失与 null 不产生字段。
func addStringsField(fields map[string]any, key string, values []string) {
	if values == nil {
		return
	}
	clone := make([]string, len(values))
	copy(clone, values)
	fields[key] = clone
}

// addRawField 仅在客户端实际发送了非空、非 null 值时记录。值按通用结构解析
// 以便 DLP 递归检查嵌套字符串；原始形状保留在事件 Raw 中。
func addRawField(fields map[string]any, key string, raw json.RawMessage) {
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

// redactedToolInput 把 DLP 脱敏后的完整 tool_input 对象编码为 updated_input，
// 并按策略的 replacement 替换脱敏占位符。输入必须是 JSON 对象；非对象或
// 序列化失败返回 nil，writer 会据此显式 deny，绝不输出部分改写。
func redactedToolInput(v any, replacement string) json.RawMessage {
	if _, ok := v.(map[string]any); !ok {
		return nil
	}
	if replacement != "" {
		v = runtime.ReplaceRedactionPlaceholders(v, replacement)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return data
}

// writeDecision 把本地策略决定写回 stdout。放行、无规则或 Observe 事件一律输出
// 空（Cursor 视为无意见）。redacted 是调用方用 redactedToolInput 生成的、
// 基于 DLP 脱敏后 tool_input 的完整对象；只有能安全改写的 preToolUse redact
// 才输出 allow，否则显式 deny。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	switch e.HookEventName {
	case eventPreToolUse:
		return writePreToolUseDecision(w, e, d, redacted)
	case eventSubagentStart, eventBeforeShellExecution, eventBeforeMCPExecution, eventBeforeReadFile:
		if d.Action != runtime.ActionDeny {
			return nil
		}
		return encodeDecision(w, permissionOutput{
			Permission:  "deny",
			UserMessage: orFallback(d.Reason, reasonDenyFallback),
		})
	case eventBeforeTabFileRead:
		// 官方输出只有 permission，不提供 user_message；策略原因只写 spool。
		if d.Action != runtime.ActionDeny {
			return nil
		}
		return encodeDecision(w, permissionOutput{Permission: "deny"})
	case eventBeforeSubmitPrompt:
		if d.Action != runtime.ActionDeny {
			return nil
		}
		return encodeDecision(w, promptSubmitOutput{
			Continue:    false,
			UserMessage: orFallback(d.Reason, reasonPromptFallback),
		})
	default:
		// 其余 14 个事件只观察，任何决策都不输出。
		return nil
	}
}

// writePreToolUseDecision 实现 preToolUse 的决策表：deny 直接拒绝；redact 只在
// 能生成完整合法 updated_input 时 allow，否则显式 deny。
func writePreToolUseDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	switch d.Action {
	case runtime.ActionDeny:
		return encodeDecision(w, permissionOutput{
			Permission:  "deny",
			UserMessage: orFallback(d.Reason, reasonDenyFallback),
		})
	case runtime.ActionRedact:
		if reason := updatedInputRejection(e, redacted); reason != "" {
			return encodeDecision(w, permissionOutput{
				Permission:  "deny",
				UserMessage: withPolicyReason(reason, d.Reason),
			})
		}
		return encodeDecision(w, permissionOutput{
			Permission:   "allow",
			UpdatedInput: redacted,
		})
	default:
		return nil
	}
}

// updatedInputRejection 返回拒绝自动改写的原因；为空表示可以输出 allow。
// redact 的 allow 会跳过 Cursor 正常审批，任一条件不满足都必须 deny。
func updatedInputRejection(e HookEvent, redacted json.RawMessage) string {
	if len(bytes.TrimSpace(redacted)) == 0 {
		return reasonRedactSerialize
	}
	var updated any
	if err := decodeJSON(redacted, &updated); err != nil {
		return reasonRedactSerialize
	}
	updatedObject, ok := updated.(map[string]any)
	if !ok {
		return reasonRedactNonObject
	}
	if strings.TrimSpace(e.ToolName) == "" {
		return reasonRedactMissingTool
	}

	var original any
	if err := decodeJSON(e.ToolInput, &original); err != nil {
		return reasonRedactNonObject
	}
	originalObject, ok := original.(map[string]any)
	if !ok {
		return reasonRedactNonObject
	}
	// updated_input 必须保留原 tool_input 的全部顶层字段，不得只回写被脱敏的子键。
	for key := range originalObject {
		if _, ok := updatedObject[key]; !ok {
			return reasonRedactIncomplete
		}
	}
	if e.ToolName == toolShell {
		if _, ok := updatedObject["command"].(string); !ok {
			return reasonRedactShellCommand
		}
	}
	return ""
}

func decodeJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}

// encodeDecision 写出单个 JSON 对象；空输出由调用方直接返回 nil，不写 "{}"。
func encodeDecision(w io.Writer, v any) error {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		return fmt.Errorf("写入 Cursor 决策失败: %w", err)
	}
	return nil
}

// orFallback 在策略没有给出原因时返回兜底文案，避免 omitempty 丢掉 golden
// 要求存在的 user_message 字段。
func orFallback(reason, fallback string) string {
	if reason != "" {
		return reason
	}
	return fallback
}

// withPolicyReason 把策略给出的原因附加到诊断原因后，保留命中规则的可追溯性。
func withPolicyReason(reason, policyReason string) string {
	if policyReason == "" {
		return reason
	}
	return reason + "（" + policyReason + "）"
}
