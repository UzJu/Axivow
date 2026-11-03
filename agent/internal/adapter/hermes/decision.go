// Hermes shell hook 的决策输出契约：把本地策略决定写回 stdout。契约见
// docs/architecture/hermes-adapter-hooks.md §5。
//
// 只有 pre_tool_call 是同步控制点：allow/无规则输出空（Hermes 视为放行），
// deny 输出 Hermes 规范形态 block，redact 仅在能返回完整脱敏对象时输出
// modify，否则显式 block。其余事件（含 pre_verify）只观察，永远输出空。

package hermes

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// stdout 动作与固定文案。Axivow 只输出 Hermes 规范形态 {"action":...}，不输出
// Claude/Cursor 兼容的 {"decision":"block","reason":...}，避免双写歧义。
const (
	actionBlock  = "block"
	actionModify = "modify"

	// unsafeModifyMessage 是契约 §5.2 规定的固定文案：tool_input 非对象、
	// 脱敏失败或序列化失败时使用，不输出部分改写。
	unsafeModifyMessage = "Axivow: 无法安全改写工具参数"
	// denyFallbackMessage 保证策略没有附加原因时 block.message 仍非空
	// （契约 §5.1）。
	denyFallbackMessage = "策略拒绝，无附加原因"
)

// blockOutput 是 Hermes 的阻断输出。
type blockOutput struct {
	Action  string `json:"action"`
	Message string `json:"message"`
}

// modifyOutput 是 Hermes 的改写输出。args 必须是完整对象：Hermes 做浅合并，
// 未改写的键也要原样带回。
type modifyOutput struct {
	Action string         `json:"action"`
	Args   map[string]any `json:"args"`
}

// writeDecision 把本地策略决定写回 stdout。只有 pre_tool_call 会输出内容：
//   - allow/无规则：空输出；
//   - deny：{"action":"block","message":"<reason>"}，reason 为空时用固定文案；
//   - redact 且 tool_input 是 JSON 对象、scrubbedArgs 可序列化：
//     {"action":"modify","args":<完整脱敏对象>}；
//   - redact 但 tool_input 非对象或无法生成合法 args：
//     {"action":"block","message":"Axivow: 无法安全改写工具参数"}。
//
// pre_verify 及其余事件永远输出空。scrubbedArgs 必须来自脱敏后的
// Fields["tool_input"]；本函数绝不读取或回退到原始 e.ToolInput。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, scrubbedArgs map[string]any) error {
	if e.HookEventName != eventPreToolCall {
		return nil
	}
	switch d.Action {
	case runtime.ActionDeny:
		return encodeOutput(w, blockOutput{
			Action:  actionBlock,
			Message: ruleexec.BrandReason(firstNonEmpty(d.Reason, denyFallbackMessage)),
		})
	case runtime.ActionRedact:
		args, ok := safeModifyArgs(e, scrubbedArgs)
		if !ok {
			return encodeOutput(w, blockOutput{Action: actionBlock, Message: ruleexec.BrandReason(unsafeModifyMessage)})
		}
		data, err := json.Marshal(modifyOutput{Action: actionModify, Args: args})
		if err != nil {
			return encodeOutput(w, blockOutput{Action: actionBlock, Message: ruleexec.BrandReason(unsafeModifyMessage)})
		}
		_, err = w.Write(append(data, '\n'))
		return err
	default:
		// ActionAllow 与空决策都表示无意见。
		return nil
	}
}

// safeModifyArgs 校验能否安全输出 modify：调用方必须提供完整脱敏对象，原始
// tool_input 必须是 JSON 对象，且原对象的所有顶层键都必须出现在 args 中。
// Hermes 对 args 做浅合并，缺少顶层键会被解释为“删除/未提供该参数”；把增量
// 误当完整对象是最危险的退化，因此直接降级为 block。嵌套键差异不在本检查范围。
func safeModifyArgs(e HookEvent, args map[string]any) (map[string]any, bool) {
	if args == nil {
		return nil, false
	}
	original, err := decodeJSONObject(e.ToolInput)
	if err != nil || original == nil {
		return nil, false
	}
	for key := range original {
		if _, ok := args[key]; !ok {
			return nil, false
		}
	}
	return args, true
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
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{Action: runtime.ActionDeny, Reason: reason}, nil)
	return out.Bytes()
}
