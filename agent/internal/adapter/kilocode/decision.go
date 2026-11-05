// Kilo Code 决策输出：构造 axivow.kilocode.decision/v1 并按契约写出 allow/deny。
// 契约见 docs/architecture/kilocode-adapter-hooks.md §4。
//
// 决策型事件只有 tool.execute.before（allow/deny）。tool.execute.after 不是同步
// 阻断点，deny 只记录 would_block，不输出。其他观察型事件（chat.message、
// command.execute.before、experimental.session.compacting、event.*、
// plugin.loaded）不消费决策，返回 nil，由调用方保持 stdout 为空或只输出 allow。

package kilocode

import (
	"bytes"
	"encoding/json"
	"io"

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

// prepareDecision 计算出实际写给插件的决策和 spool 应记录的决策。
// 第二个返回值 nil 表示该事件只观察、不消费决策（stdout 保持为空）。
func prepareDecision(e HookEvent, decision runtime.Decision) (runtime.Decision, *Decision, string) {
	switch e.Event {
	case eventToolBefore:
		if decision.Action == runtime.ActionDeny {
			out := Decision{
				Schema: decisionSchema, Decision: "deny",
				Reason: runtime.BrandReason(decision.Reason), RuleID: decision.RuleID,
			}
			return decision, &out, ""
		}
		out := allowDecision()
		return decision, &out, ""
	case eventToolAfter:
		// tool.execute.after 不是同步阻断点：deny 只记录 would_block。
		if decision.Action == runtime.ActionDeny {
			out := allowDecision()
			return downgradeToWouldBlock(decision), &out, ""
		}
		out := allowDecision()
		return decision, &out, ""
	}
	// 观察型事件不消费决策。
	return decision, nil, ""
}

func downgradeToWouldBlock(decision runtime.Decision) runtime.Decision {
	return runtime.Decision{
		Action:      runtime.ActionAllow,
		WouldAction: runtime.ActionDeny,
		RuleID:      decision.RuleID,
		Reason:      "该事件不支持同步阻断，仅记录 would_block",
	}
}

// JudgeDeny encodes a contextual-judgment deny for the Kilo plugin.
func JudgeDeny(reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, Decision{Schema: decisionSchema, Decision: "deny", Reason: runtime.BrandReason(reason)})
	return out.Bytes()
}
