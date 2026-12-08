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
	"github.com/UzJu/Axivow/agent/internal/egress"
	"github.com/UzJu/Axivow/agent/internal/runtime"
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
	// ToolCalls is PostToolBatch's required batch array: one element per call
	// with tool_name, tool_input, tool_use_id and optional tool_response.
	ToolCalls  json.RawMessage `json:"tool_calls"`
	DurationMS json.RawMessage `json:"duration_ms"`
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
	// PermissionDecision is the PreToolUse contract (deny).
	PermissionDecision       string `json:"permissionDecision,omitempty"`
	PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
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
	return handleHook(stdin, stdout, source, spoolPath, agentInstanceID, nil, true)
}

// ObserveLaunchImage runs in the live Hook process, before helper IPC.
func ObserveLaunchImage(data []byte) *runtime.LaunchImage {
	var e HookEvent
	if isCursorPayload(data) || json.Unmarshal(data, &e) != nil || e.SessionID == "" {
		return nil
	}
	version := toolTranscriptVersion(e, time.Now().UTC())
	if e.HookEventName == "SessionStart" || version != "" {
		return captureLaunchImage(version)
	}
	return nil
}

// HandleHookWithImage consumes the separately collected local observation.
func HandleHookWithImage(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string, launch *runtime.LaunchImage) error {
	return handleHook(stdin, stdout, source, spoolPath, agentInstanceID, launch, false)
}

func handleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string, launch *runtime.LaunchImage, collect bool) error {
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
	// 只检查 Hook 实际暴露的字段；识别规则以平台策略下发为准，脱敏发生在
	// 事件离开端点之前。fields 与 raw 共享一个请求级 ScanMemo：相同字符串
	// 叶子只全量扫描一次，且二者合计受同一扫描预算约束。
	set := policy.Sensitive.DetectorSet()
	memo := runtime.NewScanMemo()
	dlp := runtime.ScrubFieldsWithMemo(set, memo, normalized.Fields)
	normalized.Fields = dlp.Fields
	// Self-protection is always on, independent of the downloaded policy mode.
	// An AI asking to remove hooks/services must not be able to disable
	// protection by first switching the policy to observe.
	decision, _ := runtime.SynchronousDecision(normalized, false)
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, policy, dlp, set, memo, decision, agentInstanceID, launch, collect)
	}
	// 模型地址命中拦截策略时，提问本身仍放行，但用 systemMessage 按实际执行层
	// 如实告知用户，避免把仅配置 DNS 层的策略描述成已拦截。
	if decision.Action == runtime.ActionAllow {
		if notice := egressBlockNotice(policy, e); notice != "" {
			return json.NewEncoder(stdout).Encode(hookOutput{SystemMessage: notice})
		}
	}
	return writeDecision(stdout, e, decision)
}

// recordHookEvents appends the scrubbed event and, when a self-protection
// deny applied, the policy decision to the local spool file for the daemon to
// upload. Raw payloads are scrubbed too; unparseable payloads are dropped
// rather than leaking secrets. set/memo 来自 HandleHook 的同一次请求，
// raw 与规范化字段共享扫描结果与预算。
func recordHookEvents(spoolPath string, e HookEvent, raw []byte, policy runtime.PolicyBundle, dlp runtime.DLPResult, set runtime.DetectorSet, memo *runtime.ScanMemo, d runtime.Decision, agentInstanceID string, launch *runtime.LaunchImage, collect bool) {
	if agentInstanceID == "" {
		agentInstanceID = ClaudeInstanceID("")
	}
	osUser := runtime.OSUserID()
	now := time.Now().UTC()
	fields := map[string]any{}
	for k, v := range dlp.Fields {
		fields[k] = v
	}
	if metadata := dlp.Metadata(false); metadata != nil {
		fields["_axivow_dlp"] = metadata
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	if _, truncated := truncateTextDelta(e.Delta); truncated {
		coverage = markTextDeltaTruncated(coverage)
	}
	scrubbedRaw, _, ok := runtime.ScrubJSONWithMemo(set, memo, raw)
	if !ok {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以整绝凭证泄漏",
		})
	}
	sessionID, sessionSource := sessionIdentity(e)
	// Record the producing process so a session-targeted Kill Switch can resolve
	// the owning Claude Code client instead of terminating every product process.
	_ = runtime.RecordSessionPID(spoolPath, sessionID, productID, os.Getpid(), runtime.PIDKindHook)
	version := toolTranscriptVersion(e, now)
	if sessionSource != "native" || (e.HookEventName != "SessionStart" && version == "") {
		launch = nil
	} else if collect {
		launch = captureLaunchImage(version)
	}
	obs := runtime.EventRecord{
		ProductVersion:  version,
		LaunchImage:     launch,
		VersionSource:   "claude-hook-tool-transcript",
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

// normalize 将 Claude Code Hook 事件映射为共享 RuntimeEvent，保留原始扩展字段。// 结构化字段（tool_input/tool_response）解析为通用值，供 DLP 递归检查；解析失败
// 时保留原字符串，仍会接受 DLP 检查。
func normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	addStringField(fields, "prompt", e.Prompt)
	addStringField(fields, "prompt_id", e.PromptID)
	addStringField(fields, "tool_name", e.ToolName)
	addStringField(fields, "tool_use_id", e.ToolUseID)
	addRawField(fields, "tool_input", e.ToolInput)
	addRawField(fields, "tool_response", e.ToolResponse)
	addRawField(fields, "tool_calls", e.ToolCalls)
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
// DLP 覆盖声明标记 not_observed，原始 JSON 仍由 recordHookEvents 保留。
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

// egressBlockNotice 在会话使用的模型地址命中拦截规则时给出用户可见提示。
// 它只影响提示文本，不改变本次提问的放行/阻断决策。
//
// 提示必须区分“策略要求拦截”和“本机确实在拦截”：策略可以只启用 DNS/hosts
// 层，而使用代理或自定义 DNS 的客户端会绕过该层。未启用任何作用于模型请求
// 的执行层时不得声称已拦截。
func egressBlockNotice(policy runtime.PolicyBundle, e HookEvent) string {
	if e.HookEventName != "UserPromptSubmit" || policy.Runtime.Egress == nil {
		return ""
	}
	// Claude Code 通过 ANTHROPIC_BASE_URL 指向模型地址；未设置时为官方默认地址。
	host := egress.HostFromAddress(os.Getenv("ANTHROPIC_BASE_URL"))
	if host == "" {
		host = "api.anthropic.com"
	}
	egressPolicy := *policy.Runtime.Egress
	// 观察模式下端点会把拦截动作降级为观察，不得提示已拦截。
	mode := egressPolicy.PublishMode(string(policy.Runtime.Mode))
	d := egressPolicy.Clamp(mode).Decide(host, productID)
	if d.Expectation != egress.ActionBlock {
		return ""
	}
	switch layers := enforcedEgressLayers(egressPolicy.Enforcement); {
	case len(layers) == 0:
		return fmt.Sprintf(
			"%s: 模型地址 %s 命中平台拦截策略，但本机没有启用能拦截模型请求的执行层（DNS、IP 规则、本地代理均为关闭），请求不会被拦截；请联系管理员调整模型访问策略。",
			securityBrand, host)
	case len(layers) == 1 && layers[0] == "DNS/hosts":
		return fmt.Sprintf(
			"%s: 模型地址 %s 命中平台拦截策略，当前仅启用 DNS/hosts 层；使用代理或自定义 DNS 的客户端仍可能访问。如需强制阻断，请在控制台启用 IP 规则层或本地代理层。",
			securityBrand, host)
	default:
		return fmt.Sprintf("%s: %s", securityBrand,
			egressPolicy.RenderBlockedNotice(host, 443, d.RuleID))
	}
}

// enforcedEgressLayers 返回真正作用于模型请求的执行层。托管配置层只把地址
// 写进受控产品的 WebFetch 配置，不覆盖模型 API 流量，因此不计入拦截能力。
func enforcedEgressLayers(e egress.Enforcement) []string {
	var layers []string
	if e.DNS == egress.LayerModeEnforce {
		layers = append(layers, "DNS/hosts")
	}
	if e.IPRules == egress.LayerModeEnforce {
		layers = append(layers, "IP 规则")
	}
	if e.Proxy == egress.LayerModeEnforce {
		layers = append(layers, "本地代理")
	}
	return layers
}

// writeDecision 将决策写回 stdout。放行时输出为空（Claude Code 视为 allow）。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	if d.Action == runtime.ActionAllow {
		return nil
	}
	out := hookOutput{}
	denyReason := brandedReason(d.Reason)
	switch e.HookEventName {
	case "PreToolUse":
		out.SystemMessage = denyReason
		out.HookSpecificOutput = &hookSpecificOutput{
			HookEventName:            e.HookEventName,
			PermissionDecision:       "deny",
			PermissionDecisionReason: denyReason,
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
// contract as a deterministic deny. It is exported for the helper's
// synchronous judge merger; only already-verified control points may call it.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{
		Action: runtime.ActionDeny,
		Reason: reason,
	})
	return out.Bytes()
}
