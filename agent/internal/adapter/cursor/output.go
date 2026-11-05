// Cursor Hook 的 stdout 决策输出：按事件选择输出结构。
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

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 策略没有附加原因时的兜底文案：golden 要求 deny/block 必须带 user_message。
const (
	reasonDenyFallback   = "策略拒绝，无附加原因"
	reasonPromptFallback = "策略阻止，无附加原因"
)

// permissionOutput 是权限类事件（preToolUse、subagentStart、
// beforeShellExecution、beforeMCPExecution、beforeReadFile、beforeTabFileRead）
// 的 stdout 结构。不声明 agent_message：契约 §5.3 明确不输出。
type permissionOutput struct {
	Permission  string `json:"permission,omitempty"`
	UserMessage string `json:"user_message,omitempty"`
}

// promptSubmitOutput 是 beforeSubmitPrompt 的 stdout 结构：只能整条阻止。
type promptSubmitOutput struct {
	Continue    bool   `json:"continue"`
	UserMessage string `json:"user_message,omitempty"`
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

// writeDecision 把本地决策写回 stdout。放行或无意见时输出为空（Cursor 视为
// 无意见）。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	switch e.HookEventName {
	case eventPreToolUse:
		if d.Action != runtime.ActionDeny {
			return nil
		}
		return encodeDecision(w, permissionOutput{
			Permission:  "deny",
			UserMessage: brandedOrFallback(d.Reason, reasonDenyFallback),
		})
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
	return runtime.BrandReason(orFallback(reason, fallback))
}

// orFallback 在策略没有给出原因时返回兜底文案，避免 omitempty 丢掉 golden
// 要求存在的 user_message 字段。
func orFallback(reason, fallback string) string {
	if reason != "" {
		return reason
	}
	return fallback
}

// JudgeDeny encodes a contextual-judgment deny using Cursor's native output.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{Action: runtime.ActionDeny, Reason: reason})
	return out.Bytes()
}
