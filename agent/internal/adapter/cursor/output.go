// Cursor Hook 的 stdout 决策输出：按事件选择输出结构、校验改写输入并降级 deny。
// 契约见 docs/architecture/cursor-adapter-hooks.md §5。
//
// 解析与 normalize 在 hook.go；HandleHook、spool 记录与会话去重由同包的
// event.go 承担。

package cursor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// toolShell 是 Cursor 内置 Shell 工具名；其 tool_input.command 必须是 string。
const toolShell = "Shell"

// 无法安全改写时写回 stdout 的原因。脱敏降级必须显式 deny，不能静默放行。
const (
	reasonRedactMissingTool  = "无法安全改写工具输入：缺少 tool_name"
	reasonRedactShellCommand = "无法安全改写工具输入：Shell 的 command 缺失或不是字符串"
	reasonRedactNonObject    = "无法安全改写工具输入：tool_input 必须是 JSON 对象"
	reasonRedactIncomplete   = "无法安全改写工具输入：updated_input 缺少原 tool_input 的字段"
	reasonRedactSerialize    = "无法安全改写工具输入：脱敏后的 tool_input 无法序列化"
	// reasonRedactDisabled 说明配置禁用了 allow+updated_input 的改写通道。
	reasonRedactDisabled = "已禁用 preToolUse 自动改写（integrations.cursor.redact_allow_updated_input=false），降级为拒绝"
	// 策略没有附加原因时的兜底文案：golden 要求 deny/block 必须带 user_message。
	reasonDenyFallback   = "策略拒绝，无附加原因"
	reasonPromptFallback = "策略阻止，无附加原因"
)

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
// 才输出 allow，否则显式 deny。保留旧签名，默认允许改写。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	return writeDecisionWithOptions(w, e, d, redacted, true)
}

// emitsDecision 报告该事件在 Cursor 上是否属于已验证的同步控制点。只有这些
// 事件允许写回 deny；其余事件即使决策为 deny 也只记录、不输出。
func emitsDecision(eventName string) bool {
	switch eventName {
	case eventPreToolUse, eventSubagentStart, eventBeforeShellExecution,
		eventBeforeMCPExecution, eventBeforeReadFile, eventBeforeTabFileRead,
		eventBeforeSubmitPrompt:
		return true
	default:
		return false
	}
}

// writeDecisionWithOptions 是 writeDecision 的可配置版本。allowUpdatedInput
// 来自 integrations.cursor.redact_allow_updated_input；为 false 时 redact 不得
// 输出 allow+updated_input，必须显式降级 deny。
func writeDecisionWithOptions(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage, allowUpdatedInput bool) error {
	switch e.HookEventName {
	case eventPreToolUse:
		return writePreToolUseDecision(w, e, d, redacted, allowUpdatedInput)
	case eventSubagentStart, eventBeforeShellExecution, eventBeforeMCPExecution, eventBeforeReadFile:
		if d.Action != runtime.ActionDeny {
			return nil
		}
		return encodeDecision(w, permissionOutput{
			Permission:  "deny",
			UserMessage: brandedOrFallback(d.Reason, reasonDenyFallback),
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
			UserMessage: brandedOrFallback(d.Reason, reasonPromptFallback),
		})
	default:
		// 其余 14 个事件只观察，任何决策都不输出。
		return nil
	}
}

// writePreToolUseDecision 实现 preToolUse 的决策表：deny 直接拒绝；redact 只在
// 能生成完整合法 updated_input 时 allow，否则显式 deny。
func writePreToolUseDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage, allowUpdatedInput bool) error {
	switch d.Action {
	case runtime.ActionDeny:
		return encodeDecision(w, permissionOutput{
			Permission:  "deny",
			UserMessage: brandedOrFallback(d.Reason, reasonDenyFallback),
		})
	case runtime.ActionRedact:
		if !allowUpdatedInput {
			return encodeDecision(w, permissionOutput{
				Permission:  "deny",
				UserMessage: brandedOrFallback(withPolicyReason(reasonRedactDisabled, d.Reason), reasonDenyFallback),
			})
		}
		if reason := updatedInputRejection(e, redacted); reason != "" {
			return encodeDecision(w, permissionOutput{
				Permission:  "deny",
				UserMessage: brandedOrFallback(withPolicyReason(reason, d.Reason), reasonDenyFallback),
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

// emittedDecision 返回 writeDecision 实际会输出的决策。preToolUse 的 redact 在
// 无法生成完整合法 updated_input 时会显式降级为 deny，此时事件记录必须与真实
// 输出一致，不能声称已脱敏。
func emittedDecision(e HookEvent, d runtime.Decision, redacted json.RawMessage) runtime.Decision {
	return emittedDecisionWithOptions(e, d, redacted, true)
}

// emittedDecisionWithOptions 把改写开关纳入降级判断：允许改写关闭时 redact
// 实际输出 deny，事件记录必须同步降级。
func emittedDecisionWithOptions(e HookEvent, d runtime.Decision, redacted json.RawMessage, allowUpdatedInput bool) runtime.Decision {
	if d.Action != runtime.ActionRedact {
		return d
	}
	reason := ""
	if !allowUpdatedInput {
		reason = reasonRedactDisabled
	} else {
		reason = updatedInputRejection(e, redacted)
	}
	if reason != "" {
		return runtime.Decision{
			Action: runtime.ActionDeny,
			RuleID: d.RuleID,
			// 策略原因可能声称已执行脱敏，与实际 deny 输出矛盾；规则归属仍由
			// rule_id 保留，原因只记录真实拒绝原因。
			Reason: withPolicyReason(reason, d.Reason),
		}
	}
	return d
}

// encodeDecision 写出单个 JSON 对象；空输出由调用方直接返回 nil，不写 "{}"。
func encodeDecision(w io.Writer, v any) error {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		return fmt.Errorf("写入 Cursor 决策失败: %w", err)
	}
	return nil
}

// brandedOrFallback 在原因缺失时使用兜底文案，并统一加上 Axivow Security
// 品牌前缀；所有面向用户的 deny 文案都必须经过它。
func brandedOrFallback(reason, fallback string) string {
	return ruleexec.BrandReason(orFallback(reason, fallback))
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

// JudgeDeny encodes a contextual-judgment deny using Cursor's native output.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{Action: runtime.ActionDeny, Reason: reason}, nil)
	return out.Bytes()
}
