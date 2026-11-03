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
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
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
	toolBash       = "Bash"
	toolPowerShell = "PowerShell"
)

// permission_mode 中允许 redact 自动改写输入的取值；兼容 camelCase 与
// snake_case 两种写法，其他值或缺失一律按“需要审批”降级为 deny。
var autoRewriteModes = map[string]bool{
	"acceptEdits":        true,
	"bypassPermissions":  true,
	"accept_edits":       true,
	"bypass_permissions": true,
}

const (
	reasonRedactNeedsApproval = "脱敏决策需要用户审批，无法自动改写工具输入"
	reasonRedactMissingTool   = "无法安全改写工具输入：缺少 tool_name"
	reasonRedactBashCommand   = "无法安全改写工具输入：Bash/PowerShell 的 command 缺失或不是字符串"
	reasonRedactNonObject     = "无法安全改写工具输入：其他工具的 tool_input 必须是 JSON 对象"
	reasonRedactSerialize     = "无法安全改写工具输入：脱敏后的 tool_input 无法序列化"
	reasonDenyFallback        = "策略拒绝，无附加原因"
	reasonPromptFallback      = "策略阻止，无附加原因"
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
		HookEventName            string          `json:"hookEventName"`
		PermissionDecision       string          `json:"permissionDecision"`
		PermissionDecisionReason string          `json:"permissionDecisionReason,omitempty"`
		UpdatedInput             json.RawMessage `json:"updatedInput,omitempty"`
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
	// 平台策略、内置运行时规则与 always-on 自保护在共享 ruleexec 中合并。
	// Qoder 的 PreToolUse/UserPromptSubmit/PermissionRequest 是已验证同步点；
	// 其他事件上的 block 只记录 would_block。会话型规则需要 session 与 spool
	// 目录，缺失时记录覆盖缺口。
	sessionID, _ := sessionIdentity(e)
	stateDir := ""
	if spoolPath != "" {
		stateDir = filepath.Dir(spoolPath)
	}
	rules := ruleexec.Evaluate(normalized, policy, ruleexec.Options{
		Matches:         dlp.Matches,
		SessionID:       sessionID,
		StateDir:        stateDir,
		RulesUnverified: true,
		Now:             time.Now(),
	})
	decision := rules.Decision
	ruleCoverage := ruleexec.AppendCoverage(rules.Coverage, qoderRuleCoverage(normalized))
	var redacted json.RawMessage
	if decision.Action == runtime.ActionRedact && e.HookEventName == eventPreToolUse {
		redacted = redactedToolInput(normalized.Fields["tool_input"], decision.Replacement)
	}
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, policy, dlp, decision, redacted, rules.Findings, ruleCoverage, agentInstanceID, v)
	}
	return writeDecision(stdout, e, decision, redacted)
}

// qoderRuleCoverage 声明内置规则在 Qoder 上无法提取的事实：命令事实提取器
// 只识别 Bash 形状，PowerShell 的命令语义未映射，不能把“未检查”当成通过。
func qoderRuleCoverage(e adapter.RuntimeEvent) []runtime.FieldCoverage {
	if e.NativeEventName != eventPreToolUse {
		return nil
	}
	tool, _ := e.Fields["tool_name"].(string)
	if !strings.EqualFold(strings.TrimSpace(tool), toolPowerShell) {
		return nil
	}
	return []runtime.FieldCoverage{{
		Path:   "tool_input.command",
		State:  runtime.CoverageNotCollected,
		Reason: "PowerShell 命令尚未映射到内置命令规则",
	}}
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

// redactedToolInput 把已脱敏的 tool_input 编码为 updatedInput。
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

// writeDecision 把本地策略决定写回 stdout。放行或未命中规则时输出为空。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	switch e.HookEventName {
	case eventPreToolUse:
		return writePreToolUseDecision(w, e, d, redacted)
	case eventPermissionRequest:
		return writePermissionRequestDecision(w, e, d)
	case eventUserPromptSubmit:
		return writePromptSubmitDecision(w, d)
	default:
		// 其余事件只观察：PostToolUse/Stop 等的阻断能力不由 Axivow 使用。
		return nil
	}
}

func writePreToolUseDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	switch d.Action {
	case runtime.ActionDeny:
		return json.NewEncoder(w).Encode(preToolUseDeny(e.HookEventName, ruleexec.BrandReason(orFallback(d.Reason, reasonDenyFallback))))
	case runtime.ActionRedact:
		if reason := updatedInputRejection(e, redacted); reason != "" {
			return json.NewEncoder(w).Encode(preToolUseDeny(e.HookEventName, ruleexec.BrandReason(withPolicyReason(reason, d.Reason))))
		}
		out := preToolUseOutput{}
		out.HookSpecificOutput.HookEventName = e.HookEventName
		out.HookSpecificOutput.PermissionDecision = "allow"
		out.HookSpecificOutput.UpdatedInput = redacted
		return json.NewEncoder(w).Encode(out)
	default:
		return nil
	}
}

// updatedInputRejection 返回拒绝自动改写的原因；为空表示可以输出 allow。
// redact 的 allow 会跳过 Qoder 正常审批，任一条件不满足都必须 deny。
func updatedInputRejection(e HookEvent, redacted json.RawMessage) string {
	if !autoRewriteModes[e.PermissionMode] {
		return reasonRedactNeedsApproval
	}
	if e.ToolName == "" {
		return reasonRedactMissingTool
	}
	if len(redacted) == 0 {
		return reasonRedactSerialize
	}
	var value any
	dec := json.NewDecoder(bytes.NewReader(redacted))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return reasonRedactSerialize
	}
	object, ok := value.(map[string]any)
	if !ok {
		return reasonRedactNonObject
	}
	if e.ToolName == toolBash || e.ToolName == toolPowerShell {
		if _, ok := object["command"].(string); !ok {
			return reasonRedactBashCommand
		}
	}
	return ""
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

func withPolicyReason(reason, policyReason string) string {
	if policyReason == "" {
		return reason
	}
	return reason + "（" + policyReason + "）"
}

func writePermissionRequestDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		return nil
	}
	out := permissionRequestOutput{}
	out.HookSpecificOutput.HookEventName = e.HookEventName
	out.HookSpecificOutput.Decision.Behavior = "deny"
	out.HookSpecificOutput.Decision.Message = ruleexec.BrandReason(d.Reason)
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
		Reason:   ruleexec.BrandReason(orFallback(d.Reason, reasonPromptFallback)),
	})
}

// JudgeDeny encodes a contextual-judgment deny using Qoder's native output.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{Action: runtime.ActionDeny, Reason: reason}, nil)
	return out.Bytes()
}
