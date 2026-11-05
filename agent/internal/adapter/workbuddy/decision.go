// WorkBuddy command hook 的 stdout 决策输出。
// 契约见 docs/architecture/workbuddy-adapter-hooks.md §5。
//
// 所有“无意见”路径都显式输出 {}：WorkBuddy 可能把空 stdout 当作非法 JSON，
// 不能用不写输出表示放行。PreToolUse 只在 deny 与 redact 成功路径输出决策；
// UserPromptSubmit 只在 deny 时输出阻断，其余事件一律无意见。

package workbuddy

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// preToolUseOutput 是 PreToolUse 的 hookSpecificOutput 信封。updatedInput 只在
// redact 成功路径输出，且必须是完整的脱敏后 tool_input。
type preToolUseOutput struct {
	HookSpecificOutput struct {
		HookEventName            string          `json:"hookEventName"`
		PermissionDecision       string          `json:"permissionDecision"`
		PermissionDecisionReason string          `json:"permissionDecisionReason,omitempty"`
		UpdatedInput             json.RawMessage `json:"updatedInput,omitempty"`
	} `json:"hookSpecificOutput"`
}

// promptSubmitOutput 是 UserPromptSubmit 的阻断输出；Continue 用指针区分
// 显式 false 与省略，避免 omitempty 把 false 丢掉。
type promptSubmitOutput struct {
	Continue *bool  `json:"continue"`
	Reason   string `json:"reason,omitempty"`
}

// noOpinion 是“无意见”输出，包含结尾换行以便逐行读取 hook stdout。
var noOpinion = []byte("{}\n")

// permission_mode 中允许 redact 自动改写输入的两个取值；其他值或缺失一律
// 按“需要审批”降级为 deny。
const (
	permissionModeAcceptEdits       = "acceptEdits"
	permissionModeBypassPermissions = "bypassPermissions"
)

// redact 降级为 deny 时的原因。stdout 的 reason 面向用户，需说明为什么拒绝。
const (
	reasonRedactNeedsApproval = "脱敏决策需要用户审批，无法自动改写工具输入"
	reasonRedactMissingTool   = "无法安全改写工具输入：缺少 tool_name"
	reasonRedactSerialize     = "无法安全改写工具输入：脱敏后的 tool_input 无法序列化"
	reasonRedactNonObject     = "无法安全改写工具输入：tool_input 必须是 JSON 对象"
	reasonRedactCommand       = "无法安全改写工具输入：命令工具的 command 缺失或不是字符串"
)

// 策略没有给出原因时的兜底文案：golden 要求 deny/block 必须带 reason 字段。
const (
	reasonDenyFallback         = "策略拒绝，无附加原因"
	reasonPromptSubmitFallback = "策略阻止，无附加原因"
)

// WriteDecision 把本地策略决定写回 hook stdout。redacted 是调用方用
// RedactedToolInput 生成的、已应用策略替换文本的 tool_input；只有据此能生成
// 合法 updatedInput 时 PreToolUse 的 redact 才输出 allow，否则显式 deny，
// 绝不静默放行。
func WriteDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	switch e.HookEventName {
	case "PreToolUse":
		return writePreToolUse(w, e, d, redacted)
	case "UserPromptSubmit":
		return writePromptSubmit(w, d)
	default:
		_, err := w.Write(noOpinion)
		return err
	}
}

// writePreToolUse 实现 PreToolUse 的决策表：deny 直接拒绝；redact 仅在无需
// 审批的 permission_mode 下且能生成合法 updatedInput 时 allow，其他情况
// 一律 deny。
func writePreToolUse(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	switch d.Action {
	case runtime.ActionDeny:
		return writePreToolUseDeny(w, e.HookEventName, ruleexec.BrandReason(orFallback(d.Reason, reasonDenyFallback)))
	case runtime.ActionRedact:
		if reason := UpdatedInputRejection(e, redacted); reason != "" {
			return writePreToolUseDeny(w, e.HookEventName, ruleexec.BrandReason(withPolicyReason(reason, d.Reason)))
		}
		out := preToolUseOutput{}
		out.HookSpecificOutput.HookEventName = e.HookEventName
		out.HookSpecificOutput.PermissionDecision = "allow"
		out.HookSpecificOutput.UpdatedInput = redacted
		return json.NewEncoder(w).Encode(out)
	default:
		_, err := w.Write(noOpinion)
		return err
	}
}

// writePreToolUseDeny 输出 PreToolUse 的 deny 决策。
func writePreToolUseDeny(w io.Writer, eventName, reason string) error {
	out := preToolUseOutput{}
	out.HookSpecificOutput.HookEventName = eventName
	out.HookSpecificOutput.PermissionDecision = "deny"
	out.HookSpecificOutput.PermissionDecisionReason = reason
	return json.NewEncoder(w).Encode(out)
}

// writePromptSubmit 在策略 deny 时阻断用户输入；其他决策输出无意见。
func writePromptSubmit(w io.Writer, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		_, err := w.Write(noOpinion)
		return err
	}
	cont := false
	return json.NewEncoder(w).Encode(promptSubmitOutput{
		Continue: &cont,
		Reason:   ruleexec.BrandReason(orFallback(d.Reason, reasonPromptSubmitFallback)),
	})
}

// RedactedToolInput 把已脱敏的 tool_input 编码为 updatedInput，并按策略的
// replacement 替换 DLP 占位符；返回 nil 表示无法安全编码，WriteDecision
// 据此显式 deny，绝不静默放行。
func RedactedToolInput(v any, replacement string) json.RawMessage {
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

// UpdatedInputRejection 返回拒绝自动改写的原因；为空表示可以输出 allow。
// redact 的 allow 会绕过 WorkBuddy 权限系统，任一条件不满足都必须 deny
// （fail closed）。
func UpdatedInputRejection(e HookEvent, redacted json.RawMessage) string {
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
	// 严格校验：首个 JSON 值之后只允许 EOF。trailing garbage 会让
	// json.RawMessage 在 Encode 时无法紧凑化并返回 error 且不写字节，
	// stdout 变空会破坏“所有输出都是合法 JSON”的不变式，这里必须显式 deny。
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return reasonRedactSerialize
	}
	object, ok := value.(map[string]any)
	if !ok {
		return reasonRedactNonObject
	}
	// 命令类工具按 CLI/IDE/Windows 风格分别出现在 tool_name 中；command 缺失
	// （例如只有 args 数组）或非 string 一律 deny，不输出部分改写。
	switch e.ToolName {
	case "Bash", "execute_command", "PowerShell", "powershell":
		if _, ok := object["command"].(string); !ok {
			return reasonRedactCommand
		}
	}
	return ""
}

// autoRewriteAllowed 报告当前 permission_mode 是否允许把 redact 直接改写为
// allow。缺失或未知取值按“需要审批”处理，不默认 bypass。
func autoRewriteAllowed(mode string) bool {
	return mode == permissionModeAcceptEdits || mode == permissionModeBypassPermissions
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

// JudgeDeny encodes a contextual-judgment deny for WorkBuddy.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = WriteDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{Action: runtime.ActionDeny, Reason: reason}, nil)
	return out.Bytes()
}
