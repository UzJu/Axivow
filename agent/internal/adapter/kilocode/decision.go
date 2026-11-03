// Kilo Code 决策输出：构造 axivow.kilocode.decision/v1、计算实际写出的决策并按
// 契约返回 redact 载荷。契约见 docs/architecture/kilocode-adapter-hooks.md §4。
//
// 决策型事件只有 tool.execute.before（allow/deny/redact）与 tool.execute.after
// （allow/redact）。tool.execute.after 虽然不能同步阻断已发生的副作用，但它仍是
// 可改写决策事件：命中 redact 且 output 含 title/output/metadata 时必须返回完整
// 替换对象。其他观察型事件（chat.message、command.execute.before、
// experimental.session.compacting、event.*、plugin.loaded）不消费决策，返回 nil，
// 由调用方保持 stdout 为空或只输出 allow。

package kilocode

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const decisionSchema = "axivow.kilocode.decision/v1"

// Decision 是 axivow.kilocode.decision/v1。reason/rule_id 必须始终存在（可为空），
// args/output 不适用时为 null。
type Decision struct {
	Schema   string         `json:"schema"`
	Decision string         `json:"decision"`
	Reason   string         `json:"reason"`
	RuleID   string         `json:"rule_id"`
	Args     map[string]any `json:"args"`
	Output   map[string]any `json:"output"`
}

func allowDecision() Decision {
	return Decision{Schema: decisionSchema, Decision: "allow"}
}

// writeDecision 把决策 JSON 写给薄插件；只有决策型 hook 才会调用。
func writeDecision(w io.Writer, d Decision) error {
	if w == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(d)
}

// prepareDecision 计算出实际写给插件的决策和 spool 应记录的决策。返回的
// emitted 必须与真实输出一致：改写无法应用时降级为 would_redact，不伪报已脱敏。
// 第二个返回值 nil 表示该事件只观察、不消费决策（stdout 保持为空）。
func prepareDecision(e HookEvent, decision runtime.Decision, dlp runtime.DLPResult) (runtime.Decision, *Decision, string) {
	switch e.Event {
	case eventToolBefore:
		switch decision.Action {
		case runtime.ActionDeny:
			out := Decision{
				Schema: decisionSchema, Decision: "deny",
				Reason: ruleexec.BrandReason(decision.Reason), RuleID: decision.RuleID,
			}
			return decision, &out, ""
		case runtime.ActionRedact:
			if args, ok := redactedObject(dlp.Fields["tool_input"], decision.Replacement); ok {
				out := Decision{
					Schema: decisionSchema, Decision: "redact",
					Reason: decision.Reason, RuleID: decision.RuleID, Args: args,
				}
				return decision, &out, ""
			}
			out := allowDecision()
			return downgradeToWouldRedact(decision), &out, gapReasonRedactFailed
		}
		out := allowDecision()
		return decision, &out, ""

	case eventToolAfter:
		// tool.execute.after 不是同步阻断点（Decide 对 deny 只返回 would_block），
		// 但它是已验证的可改写决策事件：redact 必须返回完整 output 替换对象。
		if decision.Action == runtime.ActionDeny {
			out := allowDecision()
			return downgradeToWouldBlock(decision), &out, ""
		}
		if decision.Action == runtime.ActionRedact {
			if output, ok := redactedOutput(dlp.Fields["tool_response"], decision.Replacement); ok {
				out := Decision{
					Schema: decisionSchema, Decision: "redact",
					Reason: decision.Reason, RuleID: decision.RuleID, Output: output,
				}
				return decision, &out, ""
			}
			// MCP 原始 {content,...} 等形状不盲写，只观察并计数。
			out := allowDecision()
			return downgradeToWouldRedact(decision), &out, gapReasonAfterShapeSkipped
		}
		out := allowDecision()
		return decision, &out, ""
	}
	// 观察型事件不消费决策。
	return decision, nil, ""
}

func downgradeToWouldRedact(decision runtime.Decision) runtime.Decision {
	return runtime.Decision{
		Action:      runtime.ActionAllow,
		WouldAction: runtime.ActionRedact,
		RuleID:      decision.RuleID,
		Reason:      "该 payload 形状不支持改写，仅记录 would_redact，未执行脱敏",
	}
}

func downgradeToWouldBlock(decision runtime.Decision) runtime.Decision {
	return runtime.Decision{
		Action:      runtime.ActionAllow,
		WouldAction: runtime.ActionDeny,
		RuleID:      decision.RuleID,
		Reason:      "该事件不支持同步阻断，仅记录 would_block",
	}
}

// redactedObject 返回完整替换后的对象；插件必须原地清空并重新赋值字段。
func redactedObject(value any, replacement string) (map[string]any, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	if replacement != "" {
		replaced := runtime.ReplaceRedactionPlaceholders(object, replacement)
		object, ok = replaced.(map[string]any)
		if !ok {
			return nil, false
		}
	}
	return cloneObject(object)
}

// redactedOutput 只在 output 含 title/output/metadata 时构造完整替换对象；
// MCP 原始形状返回 false，由调用方跳过并计数。
func redactedOutput(value any, replacement string) (map[string]any, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	picked := map[string]any{}
	for _, key := range []string{"title", "output", "metadata"} {
		if field, exists := object[key]; exists {
			picked[key] = field
		}
	}
	if len(picked) == 0 {
		return nil, false
	}
	return redactedObject(picked, replacement)
}

func cloneObject(object map[string]any) (map[string]any, bool) {
	data, err := json.Marshal(object)
	if err != nil {
		return nil, false
	}
	var cloned map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&cloned); err != nil {
		return nil, false
	}
	return cloned, true
}

// JudgeDeny encodes a contextual-judgment deny for the Kilo plugin.
func JudgeDeny(reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, Decision{Schema: decisionSchema, Decision: "deny", Reason: ruleexec.BrandReason(reason)})
	return out.Bytes()
}
