// Hermes shell hook 的决策输出契约：把本地决策写回 stdout。契约见
// docs/architecture/hermes-adapter-hooks.md §5。
//
// 只有 pre_tool_call 是同步控制点：allow/无决定输出空（Hermes 视为放行），
// deny 输出 Hermes 规范形态 block。其余事件（含 pre_verify）只观察，永远输出空。

package hermes

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// stdout 动作与固定文案。Axivow 只输出 Hermes 规范形态 {"action":...}，不输出
// Claude/Cursor 兼容的 {"decision":"block","reason":...}，避免双写歧义。
const (
	actionBlock = "block"

	// denyFallbackMessage 保证策略没有附加原因时 block.message 仍非空
	// （契约 §5.1）。
	denyFallbackMessage = "策略拒绝，无附加原因"
)

// blockOutput 是 Hermes 的阻断输出。
type blockOutput struct {
	Action  string `json:"action"`
	Message string `json:"message"`
}

// writeDecision 把本地决策写回 stdout。只有 pre_tool_call 会输出内容：
//   - allow/无决定：空输出；
//   - deny：{"action":"block","message":"<reason>"}，reason 为空时用固定文案。
//
// pre_verify 及其余事件永远输出空。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	if e.HookEventName != eventPreToolCall || d.Action != runtime.ActionDeny {
		return nil
	}
	return encodeOutput(w, blockOutput{
		Action:  actionBlock,
		Message: runtime.BrandReason(firstNonEmpty(d.Reason, denyFallbackMessage)),
	})
}

// encodeOutput 写一条 JSON 决策并追加换行，与其他 adapter 的 stdout 形态一致。
func encodeOutput(w io.Writer, out any) error {
	return json.NewEncoder(w).Encode(out)
}

// firstNonEmpty 返回首个非空字符串；用于保证 block.message 非空。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// JudgeDeny encodes a contextual-judgment deny for Hermes.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{Action: runtime.ActionDeny, Reason: reason})
	return out.Bytes()
}
