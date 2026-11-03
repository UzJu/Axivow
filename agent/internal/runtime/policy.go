// Package runtime 实现本地策略引擎：Observe 不改变行为，Block 仅在已验证的同步控制点执行。
package runtime

import (
	"errors"
	"fmt"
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
	// Mode 是该规则自己的执行模式，取值 "" | observe | block；空表示继承
	// Policy.Mode。规则级模式让单条规则可以在全局 Observe 下单独启用阻断，
	// 或在全局 Block 下单独降级为只观察。
	Mode Mode `json:"mode,omitempty" yaml:"mode,omitempty"`
	// Replacement 是 redact 动作的替换占位符。首阶段没有任何已验证的可改写
	// 控制点，因此只记录 would_redact 意图，不执行实际改写。
	Replacement string `json:"replacement,omitempty" yaml:"replacement,omitempty"`
}

// BuiltinRuleOverride 是平台对内置运行时规则的逐条覆盖。Enabled 缺省为
// true；Mode 为空表示使用规则默认模式（M3a 全部为 observe）。未在列表中
// 的规则完全使用默认值。Params 是规则专属参数（如 allowlist、TTL、阈值），
// 按规则目录逐条校验；旧策略没有 params 时使用规则默认值。
type BuiltinRuleOverride struct {
	ID      string         `json:"id" yaml:"id"`
	Enabled *bool          `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Mode    string         `json:"mode,omitempty" yaml:"mode,omitempty"` // ""|observe|block
	Params  map[string]any `json:"params,omitempty" yaml:"params,omitempty"`
}

// IsEnabled 返回覆盖后的启用状态；缺省启用。
func (o BuiltinRuleOverride) IsEnabled() bool {
	return o.Enabled == nil || *o.Enabled
}

// BuiltinRuleValidator 校验一条内置规则覆盖：未知 ID、未实现规则、以及
// 依赖未验证同步控制点的 block 配置都必须拒绝。规则目录由 rulepack 包在
// init 阶段注册；runtime 不导入规则目录，避免包循环依赖。
type BuiltinRuleValidator func(override BuiltinRuleOverride, products []string) error

var builtinRuleValidator BuiltinRuleValidator

// SetBuiltinRuleValidator 由内置规则目录在 init 阶段注册校验器。未注册时
// 非空的 spec.builtinRules 一律拒绝，避免在不知道规则目录时接受任意 ID。
func SetBuiltinRuleValidator(v BuiltinRuleValidator) {
	builtinRuleValidator = v
}

// validateBuiltinOverride 做与规则目录无关的结构校验，再交给已注册的目录
// 校验器判断 ID、实现状态和同步控制点。
func validateBuiltinOverride(o BuiltinRuleOverride, products []string) error {
	if strings.TrimSpace(o.ID) == "" {
		return errors.New("内置规则覆盖缺少 id")
	}
	mode := Mode(strings.TrimSpace(o.Mode))
	switch mode {
	case "", ModeObserve, ModeBlock:
	default:
		return fmt.Errorf("内置规则 %q 的 mode %q 无效（只允许 observe/block 或留空使用默认）", o.ID, o.Mode)
	}
	if builtinRuleValidator == nil {
		return fmt.Errorf("无法校验内置规则 ID %q：内置规则目录未加载", o.ID)
	}
	return builtinRuleValidator(o, products)
}

// Policy 是平台下发的版本化 Observe/Block 配置。
type Policy struct {
	Version string `json:"version" yaml:"version"`
	Mode    Mode   `json:"mode" yaml:"mode"`
	// Products 对应 spec.scope.products：非空时只评估这些产品的运行时事件。
	Products []string `json:"products,omitempty" yaml:"products,omitempty"`
	// BuiltinRules 对应 spec.builtinRules：平台对内置运行时规则的逐条覆盖。
	// 未列出的规则使用默认值（enabled=true、规则默认模式）。
	BuiltinRules []BuiltinRuleOverride `json:"builtinRules,omitempty" yaml:"builtinRules,omitempty"`
	// Detectors 对应 spec.detectors：平台下发的敏感数据识别规则。为空时
	// 使用 Agent 内置默认规则；非空时对内置分类逐项覆盖并在其上新增分类。
	Detectors []DetectorSpec `json:"detectors,omitempty" yaml:"detectors,omitempty"`
	// CaptureOriginal 对应 spec.captureOriginal：为 true 时 DLP 保存命中原文
	// 样本并随 `_axivow_dlp` 元数据上报，供授权查看。
	CaptureOriginal bool   `json:"capture_original,omitempty" yaml:"capture_original,omitempty"`
	Rules           []Rule `json:"rules" yaml:"rules"`
	// Judgment 对应 spec.runtime.judgment：同步语义研判的显式开关。
	// 缺省为 nil，旧策略保持纯本地确定性路径。
	Judgment          *JudgmentPolicy `json:"judgment,omitempty" yaml:"judgment,omitempty"`
	ExpiresAtUnixNano int64           `json:"expires_at_unix_nano,omitempty" yaml:"expires_at_unix_nano,omitempty"`
	FailureMode       FailureMode     `json:"failure_mode,omitempty" yaml:"failure_mode,omitempty"`
	// Status/StatusReason 是加载时派生的运行状态说明，不持久化。
	Status       PolicyStatus `json:"-" yaml:"-"`
	StatusReason string       `json:"-" yaml:"-"`
}

// JudgmentPolicy is the platform-owned synchronous adjudication configuration.
type JudgmentPolicy struct {
	Sync JudgmentSync `json:"sync,omitempty" yaml:"sync,omitempty"`
}

// JudgmentSync is deliberately conservative: it must be explicitly enabled and
// only applies to the listed, already verified control points.
type JudgmentSync struct {
	Enabled       bool        `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Events        []string    `json:"events,omitempty" yaml:"events,omitempty"`
	TimeoutMS     int         `json:"timeout_ms,omitempty" yaml:"timeout_ms,omitempty"`
	MinConfidence float64     `json:"min_confidence,omitempty" yaml:"min_confidence,omitempty"`
	FailureMode   FailureMode `json:"failure_mode,omitempty" yaml:"failure_mode,omitempty"`
	// RiskBlockThreshold blocks the next action of a session when its last
	// sync judgment risk score is at or above this value. 0 disables it.
	RiskBlockThreshold float64 `json:"risk_block_threshold,omitempty" yaml:"risk_block_threshold,omitempty"`
	// CanaryPercent limits sync model calls to a deterministic percentage of
	// sessions/events. 0 or 100 means all; 1..99 is a canary.
	CanaryPercent int `json:"canary_percent,omitempty" yaml:"canary_percent,omitempty"`
	// Shadow records a sync judgment but never denies.
	Shadow bool `json:"shadow,omitempty" yaml:"shadow,omitempty"`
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

// Decide 在本地评估策略。规则级 Mode 非空时优先于 Policy.Mode；Observe 永不
// 阻断；Block 仅在事件所属产品已验证的同步控制点执行。spec.scope.products 非空
// 时先按事件 AgentProduct 过滤。过期策略的规则一律不再评估：failureMode=closed
// 时在同步控制点拒绝，failureMode=open（默认）时降级为 Observe，绝不把过期策略
// 当作有效 Block。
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

	switch effectiveMode(p, rule) {
	case ModeBlock:
		if rule.Action == ActionDeny {
			if !blockSupported {
				// 不支持同步控制的事件即使规则 deny 也不能阻断，只报告。
				return Decision{Action: ActionAllow, WouldAction: ActionDeny, RuleID: rule.ID, Reason: "synchronous blocking is not supported for this event"}
			}
			return Decision{Action: ActionDeny, RuleID: rule.ID, Reason: "policy rule matched: " + rule.ID}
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
					Reason:      "redaction is not supported at this control point; recorded as would_redact",
				}
			}
			return Decision{
				Action:      ActionRedact,
				RuleID:      rule.ID,
				Replacement: rule.Replacement,
				Reason:      "policy rule matched and redaction applied: " + rule.ID,
			}
		}
	case ModeObserve:
		reason := "observe mode; recorded only"
		if rule.Action == ActionRedact {
			reason = "observe mode; recorded as would_redact"
		}
		d := Decision{Action: ActionAllow, WouldAction: rule.Action, RuleID: rule.ID, Reason: reason}
		if rule.Action == ActionRedact {
			d.Replacement = rule.Replacement
		}
		return d
	}
	return Decision{}
}

// effectiveMode 返回规则实际使用的执行模式：规则级 Mode 非空时覆盖
// Policy.Mode，否则继承全局模式。未知的规则级取值不会落入 block 分支，
// 保持失效安全（不阻断）。
func effectiveMode(p Policy, r Rule) Mode {
	if r.Mode != "" {
		return r.Mode
	}
	return p.Mode
}

// policyExpired 报告策略快照是否已过期。ExpiresAtUnixNano<=0 表示不设过期时间。
func policyExpired(p Policy, now time.Time) bool {
	return p.ExpiresAtUnixNano > 0 && now.After(time.Unix(0, p.ExpiresAtUnixNano))
}

// decideExpired 处理过期策略：默认 fail open 仅观察；配置 closed 时在同步控制点拒绝。
func decideExpired(p Policy, e adapter.RuntimeEvent) Decision {
	if normalizeFailureMode(p.FailureMode) == FailureModeClosed {
		if synchronousEventForProduct(string(e.Product), e.NativeEventName) {
			return Decision{Action: ActionDeny, Reason: "policy expired with failureMode=closed; synchronous control point denied"}
		}
		return Decision{Action: ActionAllow, WouldAction: ActionDeny, Reason: "policy expired with failureMode=closed, but synchronous blocking is not supported for this event"}
	}
	return Decision{Action: ActionAllow, Reason: "policy expired with failureMode=open; downgraded to observe"}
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
