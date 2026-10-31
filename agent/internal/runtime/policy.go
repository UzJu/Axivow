// Package runtime 实现本地策略引擎：Observe 不改变行为，Block 仅在已验证的同步控制点执行。
package runtime

import (
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// Mode 是策略执行模式。
type Mode string

const (
	ModeObserve Mode = "observe"
	ModeBlock   Mode = "block"
)

// FailureMode 决定策略过期或不可用时的失败行为。
// open：降级为 Observe，继续采集但不阻断（默认）；closed：在同步控制点默认拒绝。
type FailureMode string

const (
	FailureModeOpen   FailureMode = "open"
	FailureModeClosed FailureMode = "closed"
)

// PolicyStatus 说明本地策略快照当前的实际状态，供上层展示和上报。
// 该字段由 LoadPolicy/Decide 派生，不写入缓存文件。
type PolicyStatus string

const (
	PolicyStatusActive            PolicyStatus = "active"
	PolicyStatusExpiredFailOpen   PolicyStatus = "expired_fail_open"
	PolicyStatusExpiredFailClosed PolicyStatus = "expired_fail_closed"
	PolicyStatusInvalid           PolicyStatus = "invalid"
	PolicyStatusMissing           PolicyStatus = "missing"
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
	// Replacement 是 redact 动作的替换占位符。首阶段没有任何已验证的可改写
	// 控制点，因此只记录 would_redact 意图，不执行实际改写。
	Replacement string `json:"replacement,omitempty" yaml:"replacement,omitempty"`
}

// Policy 是平台下发的版本化 Observe/Block 配置。
type Policy struct {
	Version string `json:"version" yaml:"version"`
	Mode    Mode   `json:"mode" yaml:"mode"`
	// Products 对应 spec.scope.products：非空时只评估这些产品的运行时事件。
	Products []string `json:"products,omitempty" yaml:"products,omitempty"`
	// Detectors 对应 spec.detectors：平台下发的敏感数据识别规则。为空时
	// 使用 Agent 内置默认规则；非空时对内置分类逐项覆盖并在其上新增分类。
	Detectors         []DetectorSpec `json:"detectors,omitempty" yaml:"detectors,omitempty"`
	Rules             []Rule         `json:"rules" yaml:"rules"`
	ExpiresAtUnixNano int64          `json:"expires_at_unix_nano,omitempty" yaml:"expires_at_unix_nano,omitempty"`
	FailureMode       FailureMode    `json:"failure_mode,omitempty" yaml:"failure_mode,omitempty"`
	// Status/StatusReason 是加载时派生的运行状态说明，不持久化。
	Status       PolicyStatus `json:"-" yaml:"-"`
	StatusReason string       `json:"-" yaml:"-"`
}

// Decision 是一次策略评估的结果。
type Decision struct {
	Action      Action `json:"action"`
	Reason      string `json:"reason,omitempty"`
	RuleID      string `json:"rule_id,omitempty"`
	WouldAction Action `json:"would_action,omitempty"` // Observe 或不可执行时本会执行的动作
	// Replacement 记录 redact 规则配置的替换占位符；不代表已执行改写。
	Replacement string `json:"replacement,omitempty"`
}

// Decide 在本地评估策略。Observe 永不阻断；Block 仅在事件所属产品已验证的
// 同步控制点执行。spec.scope.products 非空时先按事件 AgentProduct 过滤。
// 过期策略的规则一律不再评估：failureMode=closed 时在同步控制点拒绝，
// failureMode=open（默认）时降级为 Observe，绝不把过期策略当作有效 Block。
// matches 由 DLP 产生：键为数据分类，以及 "字段路径\x00分类"（Rule.Field 与
// Rule.Detector 可单独或组合匹配）。
func Decide(p Policy, e adapter.RuntimeEvent, matches map[string]bool) Decision {
	if !policyAppliesToProduct(p, e.Product) {
		return Decision{}
	}
	if policyExpired(p, time.Now()) {
		return decideExpired(p, e)
	}
	rule, hit := matchRule(p, e, matches)
	if !hit {
		return Decision{}
	}
	blockSupported := synchronousEventForProduct(string(e.Product), e.NativeEventName)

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
			// 只有 Claude Code PreToolUse 的 updatedInput 是已验证的可改写控制点。
			// 其他产品/事件不得静默降级：记录 would_redact，不声称已脱敏。
			if !redactableEventForProduct(string(e.Product), e.NativeEventName) {
				return Decision{
					Action:      ActionAllow,
					WouldAction: ActionRedact,
					RuleID:      rule.ID,
					Replacement: rule.Replacement,
					Reason:      "该控制点不支持改写，仅记录 would_redact，未执行脱敏",
				}
			}
			return Decision{
				Action:      ActionRedact,
				RuleID:      rule.ID,
				Replacement: rule.Replacement,
				Reason:      "命中策略规则并执行脱敏：" + rule.ID,
			}
		}
	case ModeObserve:
		reason := "Observe 模式，仅记录"
		if rule.Action == ActionRedact {
			reason = "Observe 模式，仅记录 would_redact，未执行脱敏"
		}
		d := Decision{Action: ActionAllow, WouldAction: rule.Action, RuleID: rule.ID, Reason: reason}
		if rule.Action == ActionRedact {
			d.Replacement = rule.Replacement
		}
		return d
	}
	return Decision{}
}

// policyExpired 报告策略快照是否已过期。ExpiresAtUnixNano<=0 表示不设过期时间。
func policyExpired(p Policy, now time.Time) bool {
	return p.ExpiresAtUnixNano > 0 && now.After(time.Unix(0, p.ExpiresAtUnixNano))
}

// decideExpired 处理过期策略：默认 fail open 仅观察；配置 closed 时在同步控制点拒绝。
func decideExpired(p Policy, e adapter.RuntimeEvent) Decision {
	if normalizeFailureMode(p.FailureMode) == FailureModeClosed {
		if synchronousEventForProduct(string(e.Product), e.NativeEventName) {
			return Decision{Action: ActionDeny, Reason: "策略已过期且 failureMode=closed，同步控制点默认拒绝"}
		}
		return Decision{Action: ActionAllow, WouldAction: ActionDeny, Reason: "策略已过期且 failureMode=closed，但该事件不支持同步阻断"}
	}
	return Decision{Action: ActionAllow, Reason: "策略已过期且 failureMode=open，降级为 Observe"}
}

// normalizeFailureMode 把空值或未知值按默认 open 处理。
func normalizeFailureMode(f FailureMode) FailureMode {
	if f == FailureModeClosed {
		return FailureModeClosed
	}
	return FailureModeOpen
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
		if matches[r.Field+"\x00"+r.Detector] {
			return true
		}
		// Field 可以指向对象（如 tool_input），命中其嵌套路径下的分类。
		prefix := r.Field + "."
		suffix := "\x00" + r.Detector
		for k := range matches {
			if strings.HasPrefix(k, prefix) && strings.HasSuffix(k, suffix) {
				return true
			}
		}
		return false
	case r.Detector != "":
		return matches[r.Detector]
	case r.Field != "":
		// Field 可以指向对象（如 tool_input）：除精确的「字段\x00分类」外，
		// 还要匹配嵌套路径「字段.子路径\x00分类」，否则 field-only 规则会漏掉
		// tool_input.command 这类实体字段下的分类。
		for _, prefix := range []string{r.Field + "\x00", r.Field + "."} {
			for k := range matches {
				if len(k) > len(prefix) && strings.HasPrefix(k, prefix) {
					return true
				}
			}
		}
		return false
	default:
		return true
	}
}
