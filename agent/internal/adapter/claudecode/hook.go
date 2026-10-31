// Package claudecode 的 Hook 处理器：作为 Settings Hook 子命令运行，从 stdin 读单个
// Claude Code Hook 事件 JSON，本地评估策略后向 stdout 写决策（block/deny）或空输出（放行）。
package claudecode

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/procinspect"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// maxHookInput 限制 Hook 输入大小（计划约定 1 MiB）。
const maxHookInput = 1 << 20

const (
	productID      = "claude-code"
	adapterVersion = "0.1.0"
)

// productPIDEnumerator 提供进程枚举器；测试可注入合成进程链，生产路径始终
// 使用当前平台枚举器。
var productPIDEnumerator = procinspect.DefaultEnumerator

// HookEvent 是 Claude Code Settings Hook 的输入信封。官方文档中的公共字段与
// 常用事件字段显式声明以进入 normalize；结构不确定的字段使用 json.RawMessage
// 保留原始值。未声明的字段不会丢弃，原始 JSON 仍由 recordHookEvents 保留。
type HookEvent struct {
	HookEventName  string          `json:"hook_event_name"`
	SessionID      string          `json:"session_id"`
	PromptID       string          `json:"prompt_id"`
	TranscriptPath string          `json:"transcript_path"`
	Cwd            string          `json:"cwd"`
	ScratchpadDir  string          `json:"scratchpad_dir"`
	PermissionMode string          `json:"permission_mode"`
	Effort         json.RawMessage `json:"effort"`
	AgentID        string          `json:"agent_id"`
	AgentType      string          `json:"agent_type"`
	Prompt         string          `json:"prompt"`
	ToolName       string          `json:"tool_name"`
	ToolUseID      string          `json:"tool_use_id"`
	ToolInput      json.RawMessage `json:"tool_input"`
	ToolResponse   json.RawMessage `json:"tool_response"`
	DurationMS     json.RawMessage `json:"duration_ms"`
	MCPServer      string          `json:"mcp_server"`
	Error          json.RawMessage `json:"error"`
	IsInterrupt    *bool           `json:"is_interrupt"`
	// LastAssistantMessage is the Stop/SubagentStop final assistant text; the
	// transcript file may lag behind it.
	LastAssistantMessage  string          `json:"last_assistant_message"`
	Reason                string          `json:"reason"`
	FromModel             string          `json:"from_model"`
	ToModel               string          `json:"to_model"`
	TaskID                string          `json:"task_id"`
	TaskSubject           string          `json:"task_subject"`
	TaskDescription       string          `json:"task_description"`
	PermissionSuggestions json.RawMessage `json:"permission_suggestions"`
	Action                json.RawMessage `json:"action"`
	Content               json.RawMessage `json:"content"`
}

// hookOutput 是写回 stdout 的 Hook 决策。
type hookOutput struct {
	Decision           string              `json:"decision,omitempty"`
	Reason             string              `json:"reason,omitempty"`
	HookSpecificOutput *hookSpecificOutput `json:"hookSpecificOutput,omitempty"`
}

type hookSpecificOutput struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason"`
	// UpdatedInput carries the redacted tool input for an allow decision.
	UpdatedInput json.RawMessage `json:"updatedInput,omitempty"`
}

// isCursorPayload 识别 Cursor 形状的 stdin：存在 Cursor 独有的 cursor_version，
// 或存在 conversation_id 且不存在 session_id。Cursor 的 sessionStart/sessionEnd
// 会同时带 session_id 与 cursor_version，因此 session_id 不能单独否定前一个条件。
// 无法解析的输入不在这里吞掉，交由正常解析路径返回诊断错误。
func isCursorPayload(raw []byte) bool {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return false
	}
	if _, ok := probe["cursor_version"]; ok {
		return true
	}
	if _, ok := probe["session_id"]; ok {
		return false
	}
	_, hasConversation := probe["conversation_id"]
	return hasConversation
}

// HandleHook 从 stdin 读取事件、评估策略、向 stdout 写决策，并把脱敏事件与策略决定追加到
// 本地事件缓冲文件（spoolPath 为空时不写）。诊断错误返回 error（由调用方写 stderr）。
func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, agentInstanceID string) error {
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		return errors.New("Hook 输入超过 1 MiB 上限")
	}
	// 第三方导入保护：Cursor 可能把同一份 command hook 配置带到 Claude Code，
	// 或环境里存在共享注册。Cursor 载荷没有 session_id、带 cursor_version 或
	// conversation_id；在解析和策略评估前直接忽略，不写 spool、不输出决策。
	if isCursorPayload(data) {
		fmt.Fprintln(os.Stderr, "Axivow Hook：忽略 Cursor 形状的输入（第三方导入保护）")
		return nil
	}
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return errors.New("Hook 输入不是有效 JSON")
	}
	normalized := normalize(e)
	// 只检查 Hook 实际暴露的字段；识别规则以平台策略下发为准，内置规则只是
	// 策略未声明分类时的兜底。脱敏发生在事件离开端点之前。
	dlp := runtime.ScrubFieldsWith(p.DetectorSet(), normalized.Fields)
	normalized.Fields = dlp.Fields
	decision := runtime.Decide(p, normalized, dlp.Matches)
	var redacted json.RawMessage
	if decision.Action == runtime.ActionRedact && e.HookEventName == "PreToolUse" {
		redacted = redactedToolInput(normalized.Fields["tool_input"], decision.Replacement)
	}
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, p, dlp, decision, agentInstanceID)
	}
	return writeDecision(stdout, e, decision, redacted)
}

// recordHookEvents appends the scrubbed event and, when a rule applied, the
// policy decision to the local spool file for the daemon to upload. Raw
// payloads are scrubbed too; unparseable payloads are dropped rather than
// leaking secrets.
func recordHookEvents(spoolPath string, e HookEvent, raw []byte, p runtime.Policy, dlp runtime.DLPResult, d runtime.Decision, agentInstanceID string) {
	if agentInstanceID == "" {
		agentInstanceID = ClaudeInstanceID("")
	}
	osUser := runtime.OSUserID()
	now := time.Now().UTC()
	fields := map[string]any{}
	for k, v := range dlp.Fields {
		fields[k] = v
	}
	if metadata := dlp.Metadata(d.Action == runtime.ActionRedact); metadata != nil {
		fields["_axivow_dlp"] = metadata
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(p.DetectorSet(), raw)
	if !ok {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以整绝凭证泄漏",
		})
	}
	sessionID, sessionSource := sessionIdentity(e)
	// Record the resolved product process (not the hook process itself) so a
	// session-targeted Kill Switch can verify a fresh PID. 解析失败时不写记录，
	// 会话级 kill 会明确报告无可终止进程。
	if pid, ok := procinspect.ResolveProductPID(productID, os.Getpid(), productPIDEnumerator()); ok {
		_ = runtime.RecordSessionPID(spoolPath, sessionID, productID, pid)
	}
	obs := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: e.HookEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurface(),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        osUser,
		AgentInstanceID: agentInstanceID,
		Fields:          fields,
		Raw:             scrubbedRaw,
		Coverage:        coverage,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, obs)
	if d.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, d)
	dec := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: "AxivowPolicyDecision",
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurface(),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        osUser,
		AgentInstanceID: agentInstanceID,
		Fields: map[string]any{
			"action":           action,
			"rule_id":          d.RuleID,
			"policy_version":   p.Version,
			"control_point":    e.HookEventName,
			"reason":           d.Reason,
			"execution_status": execStatus,
			"target_event_id":  obs.EventID,
			"detected":         categoriesOf(dlp),
		},
		ObservedAt: now,
	}
	_ = runtime.AppendEventRecord(spoolPath, dec)
}

// sessionIdentity returns the native session id, or a synthetic key derived
// from the transcript path when the client provides none. The synthetic key is
// stable within one transcript and never merges across sessions.
// syntheticSessionID is generated once per hook process when the source provides
// no session id. It scopes correlation to this Claude process only.
var syntheticSessionID = newEventID()

func sessionIdentity(e HookEvent) (string, string) {
	if e.SessionID != "" {
		return e.SessionID, "native"
	}
	if e.TranscriptPath != "" {
		sum := sha256.Sum256([]byte(e.TranscriptPath))
		return "transcript-" + hex.EncodeToString(sum[:8]), "synthetic"
	}
	return "synthetic-" + syntheticSessionID, "synthetic"
}

func categoriesOf(dlp runtime.DLPResult) []string {
	out := make([]string, 0, len(dlp.Detections))
	for _, d := range dlp.Detections {
		out = append(out, d.Category)
	}
	return out
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// normalize 将 Claude Code Hook 事件映射为共享 RuntimeEvent，保留原始扩展字段。
// 结构化字段（tool_input/tool_response）解析为通用值，供 DLP 递归检查；解析失败
// 时保留原字符串，仍会接受 DLP 检查。
func normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	addStringField(fields, "prompt", e.Prompt)
	addStringField(fields, "prompt_id", e.PromptID)
	addStringField(fields, "tool_name", e.ToolName)
	addStringField(fields, "tool_use_id", e.ToolUseID)
	addRawField(fields, "tool_input", e.ToolInput)
	addRawField(fields, "tool_response", e.ToolResponse)
	addStringField(fields, "cwd", e.Cwd)
	addStringField(fields, "scratchpad_dir", e.ScratchpadDir)
	addStringField(fields, "permission_mode", e.PermissionMode)
	if len(e.Effort) > 0 {
		effort := decodeJSONValue(e.Effort)
		if effort != nil {
			fields["effort"] = effort
			if object, ok := effort.(map[string]any); ok {
				if level, ok := object["level"].(string); ok && level != "" {
					fields["effort_level"] = level
				}
			}
		}
	}
	addStringField(fields, "agent_id", e.AgentID)
	addStringField(fields, "agent_type", e.AgentType)
	addRawField(fields, "duration_ms", e.DurationMS)
	addStringField(fields, "mcp_server", e.MCPServer)
	addRawField(fields, "error", e.Error)
	if e.IsInterrupt != nil {
		fields["is_interrupt"] = *e.IsInterrupt
	}
	addStringField(fields, "last_assistant_message", e.LastAssistantMessage)
	addStringField(fields, "reason", e.Reason)
	addStringField(fields, "from_model", e.FromModel)
	addStringField(fields, "to_model", e.ToModel)
	addStringField(fields, "task_id", e.TaskID)
	addStringField(fields, "task_subject", e.TaskSubject)
	addStringField(fields, "task_description", e.TaskDescription)
	addRawField(fields, "permission_suggestions", e.PermissionSuggestions)
	addRawField(fields, "action", e.Action)
	addRawField(fields, "content", e.Content)
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurface()),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.TranscriptPath,
		Fields:          fields,
	}
}

// addStringField records a present, non-empty scalar field.
func addStringField(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

// addRawField records a raw JSON value only when the client actually sent a
// non-null value. The value is decoded generically so DLP can inspect nested
// strings; the original field shape stays in the raw event record.
func addRawField(fields map[string]any, key string, raw json.RawMessage) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return
	}
	fields[key] = decodeJSONValue(raw)
}

// decodeJSONValue parses a JSON payload into generic values, keeping numbers
// as json.Number to avoid precision loss.
func decodeJSONValue(raw []byte) any {
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return string(raw)
	}
	return v
}

// writeDecision 将决策写回 stdout。放行时输出为空（Claude Code 视为 allow）。
// PreToolUse 的 redact 只有在能生成 updatedInput 时才以 allow 放行改写后的输入；
// 生成失败时显式 deny，绝不静默降级。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	if d.Action == runtime.ActionAllow {
		return nil
	}
	out := hookOutput{}
	switch e.HookEventName {
	case "PreToolUse":
		switch d.Action {
		case runtime.ActionDeny:
			out.HookSpecificOutput = &hookSpecificOutput{
				HookEventName:            e.HookEventName,
				PermissionDecision:       "deny",
				PermissionDecisionReason: d.Reason,
			}
		case runtime.ActionRedact:
			if len(redacted) == 0 {
				out.HookSpecificOutput = &hookSpecificOutput{
					HookEventName:            e.HookEventName,
					PermissionDecision:       "deny",
					PermissionDecisionReason: "脱敏失败，拒绝执行",
				}
			} else {
				out.HookSpecificOutput = &hookSpecificOutput{
					HookEventName:            e.HookEventName,
					PermissionDecision:       "allow",
					PermissionDecisionReason: d.Reason,
					UpdatedInput:             redacted,
				}
			}
		}
	case "UserPromptSubmit":
		out.Decision = "block"
		out.Reason = d.Reason
	}
	if out.Decision == "" && out.HookSpecificOutput == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(out)
}

// redactedToolInput marshals the scrubbed tool input and applies the policy's
// replacement text to DLP placeholders. It returns nil if the value cannot be
// encoded, which the writer turns into an explicit deny.
func redactedToolInput(v any, replacement string) json.RawMessage {
	if v == nil {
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
