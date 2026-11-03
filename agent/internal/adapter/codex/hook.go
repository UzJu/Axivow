// Codex Hook 的事件处理入口、解析、normalize 与 stdout 决策输出。
// 契约见 docs/architecture/codex-adapter-hooks.md。
//
// 本文件包含 HandleHook、stdin 事件解析、normalize 与 writeDecision 及其辅助
// 函数；spool 记录与会话身份推导在同包的 event.go。

package codex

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

// 官方事件名。只注册契约事件目录中的 12 个官方事件。
const (
	eventPreToolUse        = "PreToolUse"
	eventPermissionRequest = "PermissionRequest"
	eventUserPromptSubmit  = "UserPromptSubmit"
)

// maxHookInput 限制 Hook 输入大小（契约 §6 与 Claude Code 路径一致）。
const maxHookInput = 1 << 20

// 超大输入与解析失败时写入 coverage gap 的原因。detail 只保留错误概述，
// 绝不携带原始载荷。
const (
	gapReasonOversize    = "oversize_hook_input"
	gapReasonUnparseable = "unparseable_hook_input"
)

// 工具名按事件里的 tool_name 判定，不看 hooks.json 的 matcher 别名
// （apply_patch 可被 Edit/Write 别名匹配，但事件里的 tool_name 恒为 apply_patch）。
const (
	toolBash       = "Bash"
	toolApplyPatch = "apply_patch"
)

// permission_mode 中允许 redact 自动改写输入的两个取值；其他值或缺失一律按
// “需要审批”降级为 deny。
const (
	permissionModeAcceptEdits       = "acceptEdits"
	permissionModeBypassPermissions = "bypassPermissions"
)

// Redact 降级为 deny 时的原因。stdout 的 reason 面向用户，需说明为什么拒绝。
const (
	reasonRedactNeedsApproval = "脱敏决策需要用户审批，无法自动改写工具输入"
	reasonRedactMissingTool   = "无法安全改写工具输入：缺少 tool_name"
	reasonRedactBashCommand   = "无法安全改写工具输入：Bash/apply_patch 的 command 缺失或不是字符串"
	reasonRedactNonObject     = "无法安全改写工具输入：其他工具的 tool_input 必须是 JSON 对象"
	reasonRedactSerialize     = "无法安全改写工具输入：脱敏后的 tool_input 无法序列化"
	// 策略没有附加原因时的兜底文案：golden 要求 deny/block 必须带 reason 字段，
	// 不能因 omitempty 丢失。
	reasonDenyFallback   = "策略拒绝，无附加原因"
	reasonPromptFallback = "策略阻止，无附加原因"
)

// HookEvent 是 Codex command hook 的 stdin 信封。字段按契约 §4 声明；
// tool_input/tool_response 结构因工具而异，用 json.RawMessage 保留原始值。
// transcript_path/agent_transcript_path 只作路径证据，不读取文件内容。
type HookEvent struct {
	// 公共字段
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	Model          string `json:"model"`
	TurnID         string `json:"turn_id"`
	PermissionMode string `json:"permission_mode"`
	// 事件附加字段
	Source               string          `json:"source"`
	Reason               string          `json:"reason"`
	Trigger              string          `json:"trigger"`
	AgentID              string          `json:"agent_id"`
	AgentType            string          `json:"agent_type"`
	AgentTranscriptPath  string          `json:"agent_transcript_path"`
	StopHookActive       *bool           `json:"stop_hook_active"`
	LastAssistantMessage string          `json:"last_assistant_message"`
	Prompt               string          `json:"prompt"`
	ToolName             string          `json:"tool_name"`
	ToolUseID            string          `json:"tool_use_id"`
	ToolInput            json.RawMessage `json:"tool_input"`
	ToolResponse         json.RawMessage `json:"tool_response"`
	// Extra 保留未声明的顶层字段原值，未知字段不静默丢弃；normalize 不使用它，
	// 原始 JSON 仍由调用方脱敏后写入 RuntimeEvent.Raw。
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

// preToolUseOutput 是 PreToolUse 的 stdout 结构。permissionDecision 位于
// hookSpecificOutput 内，与 promptSubmitOutput 的顶层 decision 字符串分开，
// 避免两种同名但语义不同的字段混淆。
type preToolUseOutput struct {
	HookSpecificOutput struct {
		HookEventName            string          `json:"hookEventName"`
		PermissionDecision       string          `json:"permissionDecision"`
		PermissionDecisionReason string          `json:"permissionDecisionReason,omitempty"`
		UpdatedInput             json.RawMessage `json:"updatedInput,omitempty"`
	} `json:"hookSpecificOutput"`
}

// promptSubmitOutput 是 UserPromptSubmit 的 stdout 结构。
type promptSubmitOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

// permissionRequestOutput 是 PermissionRequest 的 stdout 结构。Codex 的 allow
// 会跳过审批，Agent 只输出 deny。
type permissionRequestOutput struct {
	HookSpecificOutput struct {
		HookEventName string `json:"hookEventName"`
		Decision      struct {
			Behavior string `json:"behavior"`
			Message  string `json:"message,omitempty"`
		} `json:"decision"`
	} `json:"hookSpecificOutput"`
}

// parseHookEvent 解析 Codex 写给 command hook 的 stdin JSON。解析失败时返回
// error，调用方必须保持 stdout 为空（契约 §6：fail-open，不把未检查内容上报）。
func parseHookEvent(data []byte) (HookEvent, error) {
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return HookEvent{}, fmt.Errorf("Codex Hook 输入不是有效 JSON: %w", err)
	}
	return e, nil
}

// HandleHook 读取一个 Codex Hook 事件、本地评估策略、向 stdout 写决策，并把
// 脱敏事件与策略决定追加到 spoolPath（为空时不写）。诊断错误返回 error（由
// 调用方写 stderr），此时 stdout 保持为空。
//
// DLP 使用平台策略的规则集：事件字段经 ScrubFieldsWithFor 脱敏，原始载荷经
// ScrubJSONWith 脱敏后再写入 spool。PreToolUse 的 updatedInput 只基于脱敏后的
// tool_input 构造，绝不回退到原始 e.ToolInput。
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string) error {
	policy := source.AsPolicyBundle()
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		err := errors.New("Codex Hook 输入超过 1 MiB 上限")
		recordCoverageGap(spoolPath, gapReasonOversize, err, agentInstanceID)
		return err
	}
	e, err := parseHookEvent(data)
	if err != nil {
		// 未检查的载荷不能作为事件上报；只记录覆盖缺口。
		recordCoverageGap(spoolPath, gapReasonUnparseable, err, agentInstanceID)
		return err
	}
	normalized := normalize(e)
	dlp := runtime.ScrubFieldsWithFor(policy.Sensitive.DetectorSet(), productID, normalized.Fields)
	normalized.Fields = dlp.Fields
	// 平台策略、内置运行时规则与 always-on 自保护在共享 ruleexec 中合并。
	// 内置规则默认 observe；block 只在 Codex 已验证的同步控制点执行，其余
	// 控制点只记录 would_block。会话型规则（污点、资源计数）需要 session 与
	// spool 目录；缺失时 ruleexec/rulepack 记录覆盖缺口而不是假装检查完成。
	sessionID, _ := sessionIdentity(e)
	stateDir := ""
	if spoolPath != "" {
		stateDir = filepath.Dir(spoolPath)
	}
	rules := ruleexec.Evaluate(normalized, policy, ruleexec.Options{
		Matches:   dlp.Matches,
		SessionID: sessionID,
		StateDir:  stateDir,
		Now:       time.Now(),
	})
	decision := rules.Decision
	rulesCoverage := ruleexec.AppendCoverage(rules.Coverage, codexRuleCoverage(normalized))
	var redacted json.RawMessage
	if decision.Action == runtime.ActionRedact && e.HookEventName == eventPreToolUse {
		redacted = redactedToolInput(normalized.Fields["tool_input"], decision.Replacement)
	}
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, policy, dlp, decision, redacted, rules.Findings, rulesCoverage, agentInstanceID)
	}
	return writeDecision(stdout, e, decision, redacted)
}

// codexRuleCoverage 声明内置规则在 Codex 上无法提取的事实。apply_patch 用补丁
// 文本提交变更，内置 path 规则只识别 file_path，因此这里显式标记未检查，避免
// 把“规则未覆盖”误读成“路径规则已通过”。
func codexRuleCoverage(e adapter.RuntimeEvent) []runtime.FieldCoverage {
	if e.NativeEventName != eventPreToolUse {
		return nil
	}
	tool, _ := e.Fields["tool_name"].(string)
	if !strings.EqualFold(strings.TrimSpace(tool), toolApplyPatch) {
		return nil
	}
	return []runtime.FieldCoverage{{
		Path:   "tool_input.file_path",
		State:  runtime.CoverageNotCollected,
		Reason: "Codex apply_patch 以补丁文本提交变更，内置路径规则尚未映射",
	}}
}

// normalize 把 Codex Hook 事件映射为共享 RuntimeEvent。字段集与契约 §4.3
// 的 KnownFieldNamesFor("codex") 逐项一致；session_id/hook_event_name 映射为
// 原生 ID/事件名，transcript_path 不读取内容也不进入 Fields。
func normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	addStringField(fields, "prompt", e.Prompt)
	addStringField(fields, "tool_name", e.ToolName)
	addStringField(fields, "tool_use_id", e.ToolUseID)
	addRawField(fields, "tool_input", e.ToolInput)
	addRawField(fields, "tool_response", e.ToolResponse)
	addStringField(fields, "cwd", e.Cwd)
	addStringField(fields, "model", e.Model)
	addStringField(fields, "permission_mode", e.PermissionMode)
	addStringField(fields, "turn_id", e.TurnID)
	addStringField(fields, "source", e.Source)
	addStringField(fields, "reason", e.Reason)
	addStringField(fields, "trigger", e.Trigger)
	addStringField(fields, "agent_id", e.AgentID)
	addStringField(fields, "agent_type", e.AgentType)
	if e.StopHookActive != nil {
		fields["stop_hook_active"] = *e.StopHookActive
	}
	addStringField(fields, "last_assistant_message", e.LastAssistantMessage)
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurfaceFor(productID)),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.AgentID,
		NativeToolID:    e.ToolUseID,
		Fields:          fields,
	}
}

// addStringField 记录存在的非空标量字段；缺失与空串都不产生字段，
// 避免在覆盖声明里留下永远 not_observed 的伪字段。
func addStringField(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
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

// redactedToolInput 把已脱敏的 tool_input 编码为 updatedInput，并按策略的
// replacement 替换 DLP 占位符。返回 nil 表示无法安全编码，writer 会据此显式 deny。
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

// writeDecision 把本地策略决定写回 stdout。放行或未命中规则时输出为空（Codex
// 视为无意见）。redacted 是调用方用 redactedToolInput 生成的、已应用策略替换
// 文本的 tool_input；只有能据此生成合法 updatedInput 时 PreToolUse 的 redact
// 才输出 allow，否则显式 deny，绝不静默放行。
// JudgeDeny encodes a contextual-judgment deny using Codex's native output
// contract. It is exported for the helper's synchronous judge merger.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{
		Action: runtime.ActionDeny,
		Reason: reason,
	}, nil)
	return out.Bytes()
}

func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	switch e.HookEventName {
	case eventPreToolUse:
		return writePreToolUseDecision(w, e, d, redacted)
	case eventPermissionRequest:
		return writePermissionRequestDecision(w, e, d)
	case eventUserPromptSubmit:
		return writePromptSubmitDecision(w, e, d)
	default:
		// 其余事件只观察：PostToolUse/Stop/SubagentStop 的 block 也不输出。
		return nil
	}
}

// writePreToolUseDecision 实现 PreToolUse 的决策表：deny 直接拒绝；redact 仅在
// 无需审批的 permission_mode 下且能生成合法 updatedInput 时 allow，其他情况
// 一律 deny。所有 deny 文案带 Axivow Security 品牌；allow 仍沿用 Codex 官方
// 字段集，不附加品牌。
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
		// 官方 allow 示例只包含 permissionDecision 与 updatedInput，不输出
		// permissionDecisionReason 等非官方字段。
		out.HookSpecificOutput.UpdatedInput = redacted
		return json.NewEncoder(w).Encode(out)
	default:
		return nil
	}
}

// updatedInputRejection 返回拒绝自动改写的原因；为空表示可以输出 allow。
// redact 的 allow 会跳过 Codex 正常审批，任一条件不满足都必须 deny（fail closed）。
func updatedInputRejection(e HookEvent, redacted json.RawMessage) string {
	if !autoRewriteAllowed(e.PermissionMode) {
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
	if e.ToolName == toolBash || e.ToolName == toolApplyPatch {
		if _, ok := object["command"].(string); !ok {
			return reasonRedactBashCommand
		}
	}
	return ""
}

// autoRewriteAllowed 报告当前 permission_mode 是否允许把 redact 直接改写为
// allow。缺失或未知取值按“需要审批”处理，不默认 bypass。
func autoRewriteAllowed(mode string) bool {
	return mode == permissionModeAcceptEdits || mode == permissionModeBypassPermissions
}

// preToolUseDeny 构造 PreToolUse 的 deny 输出。
func preToolUseDeny(eventName, reason string) preToolUseOutput {
	out := preToolUseOutput{}
	out.HookSpecificOutput.HookEventName = eventName
	out.HookSpecificOutput.PermissionDecision = "deny"
	out.HookSpecificOutput.PermissionDecisionReason = reason
	return out
}

// orFallback 在策略没有给出原因时返回兜底文案，避免 omitempty 丢掉 golden
// 要求存在的 reason 字段。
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

// writePermissionRequestDecision 只输出 deny；其他决策输出为空，交回 Codex
// 正常审批流程。Agent 不输出 decision.behavior:"allow"。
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

// writePromptSubmitDecision 在策略 deny 时阻断用户输入；其他决策输出为空。
func writePromptSubmitDecision(w io.Writer, _ HookEvent, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		return nil
	}
	return json.NewEncoder(w).Encode(promptSubmitOutput{
		Decision: "block",
		Reason:   ruleexec.BrandReason(orFallback(d.Reason, reasonPromptFallback)),
	})
}
