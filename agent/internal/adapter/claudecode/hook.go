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
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

// maxHookInput 限制 Hook 输入大小（计划约定 1 MiB）。
const maxHookInput = 1 << 20

const (
	productID      = "claude-code"
	adapterVersion = "0.1.0"
)

// HookEvent 是 Claude Code Settings Hook 的输入信封。官方文档中的公共字段与
// 常用事件字段显式声明以进入 normalize；结构不确定的字段使用 json.RawMessage
// 保留原始值。未声明的字段不会丢弃，原始 JSON 仍由 recordHookEvents 保留。
type HookEvent struct {
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	PromptID       string `json:"prompt_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	ScratchpadDir  string `json:"scratchpad_dir"`
	PermissionMode string `json:"permission_mode"`
	// Source is the SessionStart origin (startup|resume|clear|compact); empty
	// for events that do not carry it.
	Source       string          `json:"source"`
	Effort       json.RawMessage `json:"effort"`
	AgentID      string          `json:"agent_id"`
	AgentType    string          `json:"agent_type"`
	Prompt       string          `json:"prompt"`
	ToolName     string          `json:"tool_name"`
	ToolUseID    string          `json:"tool_use_id"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolResponse json.RawMessage `json:"tool_response"`
	DurationMS   json.RawMessage `json:"duration_ms"`
	// MCPServer 在 Claude Code 2.1.274+ 是 { name, source } 对象（McpServerProvenance），
	// 早期或第三方形状也可能是字符串。用 RawMessage 保留原始形状，避免对象形状
	// 使整条 Hook 输入解析失败而丢失 MCP 工具事件。
	MCPServer   json.RawMessage `json:"mcp_server"`
	Error       json.RawMessage `json:"error"`
	IsInterrupt *bool           `json:"is_interrupt"`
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
	// InstructionsLoaded / FileChanged 标准化字段。Claude Code 在这些事件里
	// 通过 file_path 指向被加载/变更的记忆文件；其余字段描述加载原因与
	// 触发来源。未知字段仍保留在原始 JSON 中。
	FilePath        string          `json:"file_path"`
	MemoryType      string          `json:"memory_type"`
	LoadReason      string          `json:"load_reason"`
	Globs           json.RawMessage `json:"globs"`
	TriggerFilePath string          `json:"trigger_file_path"`
	ParentFilePath  string          `json:"parent_file_path"`
	// Event 是 FileChanged 的变更类型（change/add/remove 等）；与
	// HookEventName（hook_event_name）不同。
	Event     string `json:"event"`
	Directory string `json:"directory"`
	// MessageDisplay 的流式正文：delta 是助手正文增量，message_id 标识所属
	// 消息，index 是消息序号，final 标记该消息结束。字段缺失时保持零值，
	// normalize 只在客户端实际提供时写入规范化字段。
	Delta        string `json:"delta"`
	MessageID    string `json:"message_id"`
	MessageIndex *int   `json:"index"`
	Final        *bool  `json:"final"`
}

// hookOutput 是写回 stdout 的 Hook 决策。
type hookOutput struct {
	Decision           string              `json:"decision,omitempty"`
	Reason             string              `json:"reason,omitempty"`
	HookSpecificOutput *hookSpecificOutput `json:"hookSpecificOutput,omitempty"`
	// SystemMessage is shown to the user by clients that support it. Every deny
	// carries the Axivow Security brand so a blocked action is attributable.
	SystemMessage string `json:"systemMessage,omitempty"`
}

const securityBrand = "Axivow Security"

// brandedReason prefixes every user-visible deny with the product identity.
// Keep the prefix first so clients that truncate long reasons still show it.
func brandedReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if strings.HasPrefix(reason, securityBrand) {
		return reason
	}
	if reason == "" {
		return securityBrand + " blocked"
	}
	return securityBrand + " blocked: " + reason
}

type hookSpecificOutput struct {
	HookEventName string `json:"hookEventName"`
	// PermissionDecision is the PreToolUse contract (deny / allow).
	PermissionDecision       string `json:"permissionDecision,omitempty"`
	PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
	// UpdatedInput carries the redacted tool input for an allow decision.
	UpdatedInput json.RawMessage `json:"updatedInput,omitempty"`
	// Decision is the PermissionRequest contract (behavior + message). It is a
	// different shape from the top-level UserPromptSubmit block decision.
	Decision *permissionRequestDecision `json:"decision,omitempty"`
}

// permissionRequestDecision is the PermissionRequest answer shape. Axivow only
// emits deny: exit 2 is ignored for this event and allow would bypass the
// client's own approval flow.
type permissionRequestDecision struct {
	Behavior string `json:"behavior"`
	Message  string `json:"message"`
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
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string) error {
	policy := source.AsPolicyBundle()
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
	// 记忆事件补充文件内容哈希，用于 file_path + hash + session 关联；
	// 只记录哈希与大小，不读取/上报正文。
	attachFileEvidence(normalized.Fields, e)
	// 只检查 Hook 实际暴露的字段；识别规则以平台策略下发为准，内置规则只是
	// 策略未声明分类时的兜底。脱敏发生在事件离开端点之前。
	dlp := runtime.ScrubFieldsWith(policy.Sensitive.DetectorSet(), normalized.Fields)
	normalized.Fields = dlp.Fields
	decision := runtime.Decide(policy.Sensitive, normalized, dlp.Matches)
	// 内置运行时规则独立评估：默认 observe，平台可通过 spec.builtinRules
	// 逐条启用 block。deny 优先于 DLP 的 observe/redact；block 只在已验证的
	// 同步控制点执行，其余控制点只记录 would_block。会话型规则（污点、资源
	// 计数）把状态放在 spool 目录的 rulepack-session.json。
	sessionID, _ := sessionIdentity(e)
	stateDir := ""
	if spoolPath != "" {
		stateDir = filepath.Dir(spoolPath)
	}
	builtin := rulepack.EvaluateWithOptions(normalized, policy.Runtime.BuiltinRules, rulepack.Options{
		SessionID: sessionID,
		StateDir:  stateDir,
		Now:       time.Now(),
		Mode:      policy.BuiltinModeFallback(),
		Products:  policy.BuiltinProducts(),
	})
	decision = mergeHookDecisions(decision, builtin.Decision)
	// Self-protection is always on, independent of the downloaded policy mode.
	// An AI asking to remove hooks/services must not be able to disable
	// protection by first switching the policy to observe.
	if self, ok := runtime.SelfProtectionDecision(normalized); ok {
		decision = self
	}
	var redacted json.RawMessage
	if decision.Action == runtime.ActionRedact && e.HookEventName == "PreToolUse" {
		redacted = redactedToolInput(normalized.Fields["tool_input"], decision.Replacement)
	}
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, policy, dlp, decision, builtin, agentInstanceID)
	}
	return writeDecision(stdout, e, decision, redacted)
}

// mergeHookDecisions 合并 DLP 策略决策与内置规则决策：实际 deny 优先，
// 其次是已执行的 redact；都未执行时保留一方记录 would_*，供告警使用。
// 内置规则的 deny 只会来自已验证的同步控制点（Evaluate 已判断）。
func mergeHookDecisions(primary, builtin runtime.Decision) runtime.Decision {
	if builtin.Action == runtime.ActionDeny {
		return builtin
	}
	if primary.Action == runtime.ActionDeny {
		return primary
	}
	if primary.Action == runtime.ActionRedact {
		return primary
	}
	if builtin.WouldAction == runtime.ActionDeny {
		return builtin
	}
	if primary.RuleID != "" {
		return primary
	}
	return builtin
}

// recordHookEvents appends the scrubbed event and, when a rule applied, the
// policy decision to the local spool file for the daemon to upload. Raw
// payloads are scrubbed too; unparseable payloads are dropped rather than
// leaking secrets.
func recordHookEvents(spoolPath string, e HookEvent, raw []byte, policy runtime.PolicyBundle, dlp runtime.DLPResult, d runtime.Decision, builtin rulepack.Result, agentInstanceID string) {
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
	coverage = appendCoverage(coverage, builtin.Coverage)
	if _, truncated := truncateTextDelta(e.Delta); truncated {
		coverage = markTextDeltaTruncated(coverage)
	}
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(policy.Sensitive.DetectorSet(), raw)
	if !ok {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以整绝凭证泄漏",
		})
	}
	sessionID, sessionSource := sessionIdentity(e)
	// Record the producing process so a session-targeted Kill Switch can resolve
	// the owning Claude Code client instead of terminating every product process.
	_ = runtime.RecordSessionPID(spoolPath, sessionID, productID, os.Getpid(), runtime.PIDKindHook)
	obs := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: e.HookEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurface(),
		NativeSessionID: sessionID,
		NativeToolID:    e.ToolUseID,
		NativeAgentID:   e.AgentID,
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
	decisionFields := map[string]any{
		"action":           action,
		"rule_id":          d.RuleID,
		"policy_version":   policy.Version,
		"control_point":    e.HookEventName,
		"reason":           d.Reason,
		"execution_status": execStatus,
		"target_event_id":  obs.EventID,
		"detected":         categoriesOf(dlp),
	}
	if _, builtinRule := rulepack.Lookup(d.RuleID); builtinRule {
		decisionFields["rule_source"] = "builtin"
	}
	if findings := findingsField(builtin.Findings); len(findings) > 0 {
		decisionFields["findings"] = findings
	}
	dec := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: "AxivowPolicyDecision",
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurface(),
		NativeSessionID: sessionID,
		NativeToolID:    e.ToolUseID,
		NativeAgentID:   e.AgentID,
		SessionSource:   sessionSource,
		OSUserID:        osUser,
		AgentInstanceID: agentInstanceID,
		Fields:          decisionFields,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, dec)
}

// appendCoverage 追加覆盖证据并跳过完全重复项，避免 DLP 与内置规则对同一
// 字段给出相同结论时重复写入。
func appendCoverage(base, extra []runtime.FieldCoverage) []runtime.FieldCoverage {
	for _, item := range extra {
		duplicate := false
		for _, existing := range base {
			if existing.Path == item.Path && existing.State == item.State && existing.Reason == item.Reason {
				duplicate = true
				break
			}
		}
		if !duplicate {
			base = append(base, item)
		}
	}
	return base
}

// findingsField 把稳定排序后的内置规则命中写入决策事件；证据截断，避免把
// 完整命令或提示原文写入记录。
func findingsField(findings []rulepack.Finding) []map[string]any {
	out := make([]map[string]any, 0, len(findings))
	for _, finding := range findings {
		action := string(finding.Action)
		if action == "" && finding.WouldAction != "" {
			action = "would_" + string(finding.WouldAction)
		}
		if action == "" {
			action = "detected"
		}
		entry := map[string]any{
			"rule_id":       finding.RuleID,
			"category":      string(finding.Category),
			"severity":      finding.Severity,
			"mode":          string(finding.Mode),
			"control_point": finding.ControlPoint,
			"action":        action,
			"reason":        finding.Reason,
		}
		if evidence := compactEvidence(finding.Evidence); len(evidence) > 0 {
			entry["evidence"] = evidence
		}
		out = append(out, entry)
	}
	return out
}

// compactEvidence 限制写入决策记录的证据条数与长度。检测层保证证据本身
// 不含完整原文。
func compactEvidence(evidence []string) []string {
	if len(evidence) == 0 {
		return nil
	}
	limit := len(evidence)
	if limit > 5 {
		limit = 5
	}
	out := make([]string, 0, limit)
	for _, item := range evidence[:limit] {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if len(item) > 160 {
			item = item[:160] + "…"
		}
		out = append(out, item)
	}
	return out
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
	addStringField(fields, "source", e.Source)
	addRawField(fields, "mcp_server", e.MCPServer)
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
	addMessageDisplayFields(fields, e)
	addMemoryFields(fields, e)
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurface()),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.AgentID,
		NativeToolID:    e.ToolUseID,
		Fields:          fields,
	}
}

// addMemoryFields 标准化 InstructionsLoaded / FileChanged 的记忆字段。
// 只在对应事件上读取这些字段，避免其他事件的同名字段混入；缺失字段由
// rulepack 标记 not_collected，原始 JSON 仍由 recordHookEvents 保留。
func addMemoryFields(fields map[string]any, e HookEvent) {
	switch e.HookEventName {
	case "InstructionsLoaded", "FileChanged":
	default:
		return
	}
	addStringField(fields, "file_path", e.FilePath)
	addStringField(fields, "memory_type", e.MemoryType)
	addStringField(fields, "load_reason", e.LoadReason)
	addRawField(fields, "globs", e.Globs)
	addStringField(fields, "trigger_file_path", e.TriggerFilePath)
	addStringField(fields, "parent_file_path", e.ParentFilePath)
	addStringField(fields, "event", e.Event)
	addStringField(fields, "directory", e.Directory)
}

// maxMemoryEvidenceBytes 限制记忆文件哈希的读取大小；只记录哈希与大小，
// 不把正文写入事件。
const maxMemoryEvidenceBytes int64 = 4 << 20

// attachFileEvidence 为记忆事件补充被加载/变更文件的内容哈希，供
// file_path + hash + session 关联。文件不可读或超限时只记录状态，不中断 Hook。
func attachFileEvidence(fields map[string]any, e HookEvent) {
	if e.HookEventName != "InstructionsLoaded" && e.HookEventName != "FileChanged" {
		return
	}
	path := strings.TrimSpace(e.FilePath)
	if path == "" || !filepath.IsAbs(path) {
		fields["file_hash_state"] = "not_collected"
		return
	}
	data, err := fsread.ReadFileLimit(path, maxMemoryEvidenceBytes)
	if err != nil {
		fields["file_hash_state"] = "not_collected"
		return
	}
	sum := sha256.Sum256(data)
	fields["file_hash"] = hex.EncodeToString(sum[:])
	fields["file_size"] = int64(len(data))
	fields["file_hash_state"] = "observed"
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
	denyReason := brandedReason(d.Reason)
	switch e.HookEventName {
	case "PreToolUse":
		switch d.Action {
		case runtime.ActionDeny:
			out.SystemMessage = denyReason
			out.HookSpecificOutput = &hookSpecificOutput{
				HookEventName:            e.HookEventName,
				PermissionDecision:       "deny",
				PermissionDecisionReason: denyReason,
			}
		case runtime.ActionRedact:
			if len(redacted) == 0 {
				reason := brandedReason("redaction failed; execution denied")
				out.SystemMessage = reason
				out.HookSpecificOutput = &hookSpecificOutput{
					HookEventName:            e.HookEventName,
					PermissionDecision:       "deny",
					PermissionDecisionReason: reason,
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
		out.Reason = denyReason
		out.SystemMessage = denyReason
	case "PermissionRequest":
		// PermissionRequest 的阻断只认 decision.behavior（exit 2 无效）。
		// Axivow 不输出 allow，避免绕过客户端原有的审批流程。
		if d.Action == runtime.ActionDeny {
			out.SystemMessage = denyReason
			out.HookSpecificOutput = &hookSpecificOutput{
				HookEventName: e.HookEventName,
				Decision:      &permissionRequestDecision{Behavior: "deny", Message: denyReason},
			}
		}
	case "ConfigChange", "PostToolBatch":
		// 配置写入与批次熔断使用顶层 decision:"block" + reason。
		if d.Action == runtime.ActionDeny {
			out.Decision = "block"
			out.Reason = denyReason
			out.SystemMessage = denyReason
		}
	}
	if out.Decision == "" && out.HookSpecificOutput == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(out)
}

// JudgeDeny encodes a contextual-judgment deny using the same native output
// contract as a rule deny. It is exported for the helper's synchronous judge
// merger; only already-verified control points may call it.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{
		Action: runtime.ActionDeny,
		Reason: reason,
	}, nil)
	return out.Bytes()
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
