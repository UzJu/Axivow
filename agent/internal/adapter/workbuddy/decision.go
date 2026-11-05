// WorkBuddy command hook 的 stdout 决策输出。
// 契约见 docs/architecture/workbuddy-adapter-hooks.md §5。
//
// 所有“无意见”路径都显式输出 {}：WorkBuddy 可能把空 stdout 当作非法 JSON，
// 不能用不写输出表示放行。PreToolUse 只在 deny 时输出决策；
// UserPromptSubmit 只在 deny 时输出阻断，其余事件一律无意见。

package workbuddy

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// preToolUseOutput 是 PreToolUse 的 hookSpecificOutput 信封。
type preToolUseOutput struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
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

// 策略没有给出原因时的兜底文案：golden 要求 deny/block 必须带 reason 字段。
const (
	reasonDenyFallback         = "策略拒绝，无附加原因"
	reasonPromptSubmitFallback = "策略阻止，无附加原因"
)

// WriteDecision 把本地决策写回 hook stdout。只有 deny 会阻断，其余输出无意见。
func WriteDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	switch e.HookEventName {
	case "PreToolUse":
		return writePreToolUse(w, e, d)
	case "UserPromptSubmit":
		return writePromptSubmit(w, d)
	default:
		_, err := w.Write(noOpinion)
		return err
	}
}

// writePreToolUse 实现 PreToolUse 的 deny 输出；其他决策输出无意见。
func writePreToolUse(w io.Writer, e HookEvent, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		_, err := w.Write(noOpinion)
		return err
	}
	return writePreToolUseDeny(w, e.HookEventName, runtime.BrandReason(orFallback(d.Reason, reasonDenyFallback)))
}

// writePreToolUseDeny 输出 PreToolUse 的 deny 决策。
func writePreToolUseDeny(w io.Writer, eventName, reason string) error {
	out := preToolUseOutput{}
	out.HookSpecificOutput.HookEventName = eventName
	out.HookSpecificOutput.PermissionDecision = "deny"
	out.HookSpecificOutput.PermissionDecisionReason = reason
	return json.NewEncoder(w).Encode(out)
}

// writePromptSubmit 在 deny 时阻断用户输入；其他决策输出无意见。
func writePromptSubmit(w io.Writer, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		_, err := w.Write(noOpinion)
		return err
	}
	cont := false
	return json.NewEncoder(w).Encode(promptSubmitOutput{
		Continue: &cont,
		Reason:   runtime.BrandReason(orFallback(d.Reason, reasonPromptSubmitFallback)),
	})
}

// orFallback 在策略没有给出原因时返回兜底文案，避免 omitempty 丢掉 golden
// 要求存在的 reason 字段。
func orFallback(reason, fallback string) string {
	if reason != "" {
		return reason
	}
	return fallback
}

// JudgeDeny encodes a contextual-judgment deny for WorkBuddy.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = WriteDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{Action: runtime.ActionDeny, Reason: reason})
	return out.Bytes()
}
