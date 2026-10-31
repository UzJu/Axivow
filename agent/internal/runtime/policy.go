// Package runtime 实现本地策略引擎：Observe 不改变行为，Block 仅在已验证的同步控制点执行。
package runtime

import (
	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// Mode 是策略执行模式。
type Mode string

const (
	ModeObserve Mode = "observe"
	ModeBlock   Mode = "block"
)

// Action 是决策动作。
type Action string

const (
	ActionAllow  Action = ""
	ActionDeny   Action = "deny"
	ActionRedact Action = "redact"
)

// Rule 是策略中的单条规则。When 匹配事件与字段，Then 决定动作。
type Rule struct {
	ID       string `json:"id" yaml:"id"`
	Priority int    `json:"priority" yaml:"priority"`
	Event    string `json:"event" yaml:"event"` // 原生事件名，如 UserPromptSubmit / PreToolUse
	Field    string `json:"field" yaml:"field"`
	Detector string `json:"detector" yaml:"detector"`
	Action   Action `json:"action" yaml:"action"`
}

// Policy 是平台下发的版本化 Observe/Block 配置。
type Policy struct {
	Version string `json:"version" yaml:"version"`
	Mode    Mode   `json:"mode" yaml:"mode"`
	Rules   []Rule `json:"rules" yaml:"rules"`
}

// Decision 是一次策略评估的结果。
type Decision struct {
	Action      Action `json:"action"`
	Reason      string `json:"reason,omitempty"`
	RuleID      string `json:"rule_id,omitempty"`
	WouldAction Action `json:"would_action,omitempty"` // Observe 模式下本会执行的动作
}

// 支持同步阻断的原生控制点。其余事件只能观察，不能阻断。
var synchronousBlockEvents = map[string]bool{
	"UserPromptSubmit": true,
	"PreToolUse":       true,
}

// Decide 在本地评估策略。Observe 永不阻断；Block 仅在同步控制点执行。
// matches 由 DLP 产生：键为数据分类，以及 "字段路径\x00分类"（Rule.Field 与
// Rule.Detector 可单独或组合匹配）。
func Decide(p Policy, e adapter.RuntimeEvent, matches map[string]bool) Decision {
	rule, hit := matchRule(p, e, matches)
	if !hit {
		return Decision{}
	}
	blockSupported := synchronousBlockEvents[e.NativeEventName]

	switch p.Mode {
	case ModeBlock:
		if rule.Action == ActionDeny {
			if !blockSupported {
				// 不支持同步控制的事件即使规则 deny 也不能阻断，只报告。
				return Decision{Action: ActionAllow, WouldAction: ActionDeny, RuleID: rule.ID, Reason: "该事件不支持同步阻断"}
			}
			return Decision{Action: ActionDeny, RuleID: rule.ID, Reason: "命中策略规则：" + rule.ID}
		}
		if rule.Action == ActionRedact {
			// 首阶段没有任何已验证的可改写控制点：不得声称已脱敏。
			// 记录意图，但不改写、不阻断，由平台在发布阶段拒绝此类规则。
			return Decision{Action: ActionAllow, WouldAction: ActionRedact, RuleID: rule.ID, Reason: "该控制点不支持改写，未执行脱敏"}
		}
	case ModeObserve:
		return Decision{Action: ActionAllow, WouldAction: rule.Action, RuleID: rule.ID, Reason: "Observe 模式，仅记录"}
	}
	return Decision{}
}

// matchRule 返回命中的最高优先级规则。优先级数字越小越先评估。
func matchRule(p Policy, e adapter.RuntimeEvent, matches map[string]bool) (Rule, bool) {
	best := -1
	var chosen Rule
	found := false
	for _, r := range p.Rules {
		if r.Event != "" && r.Event != e.NativeEventName {
			continue
		}
		if !ruleMatches(r, matches) {
			continue
		}
		if !found || r.Priority < best {
			best = r.Priority
			chosen = r
			found = true
		}
	}
	return chosen, found
}

// ruleMatches applies Field/Detector scoping. A rule with neither matches any
// event of its type. A detector alone matches any field with that category; a
// field alone matches any category under that field; both require the exact
// field+category pair.
func ruleMatches(r Rule, matches map[string]bool) bool {
	switch {
	case r.Detector != "" && r.Field != "":
		return matches[r.Field+"\x00"+r.Detector]
	case r.Detector != "":
		return matches[r.Detector]
	case r.Field != "":
		prefix := r.Field + "\x00"
		for k := range matches {
			if len(k) > len(prefix) && k[:len(prefix)] == prefix {
				return true
			}
		}
		return false
	default:
		return true
	}
}
