package runtime

import "regexp"

// DecisionLabelsFor 把一次决策映射为事件记录里的 action 与 execution_status。
//
// action 描述 Axivow 做出的决定，各产品一致：denied / redacted，未执行时为
// would_block / would_redact，无命中为 detected。execution_status 描述该决定
// 走到了哪一步：Claude Code 使用 enforced；Codex、Kilo Code 与 WorkBuddy 不回执
// hook 决策是否生效，只能表达“已写出”，因此使用 emitted_deny / emitted_redact，
// 绝不声称 enforced。未执行的决定与未知产品一律 not_applied，不声称已生效。
func DecisionLabelsFor(product string, d Decision) (action, execStatus string) {
	switch d.Action {
	case ActionDeny:
		return "denied", emissionStatus(product, ActionDeny)
	case ActionRedact:
		return "redacted", emissionStatus(product, ActionRedact)
	}
	switch d.WouldAction {
	case ActionDeny:
		return "would_block", "not_applied"
	case ActionRedact:
		return "would_redact", "not_applied"
	}
	return "detected", "not_applied"
}

// DecisionLabels 是 DecisionLabelsFor 的 Claude Code 默认包装，保持既有调用方
// 与已发布标签不变。
func DecisionLabels(d Decision) (action, execStatus string) {
	return DecisionLabelsFor("claude-code", d)
}

// emissionStatus 返回已执行决定在事件记录中的 execution_status。
func emissionStatus(product string, a Action) string {
	switch product {
	case "claude-code":
		return "enforced"
	case "codex", "cline":
		// Codex 与 Cline 都不回执 hook 决策是否生效，只能表达“已写出”；
		// Cline 文件式 hook 无法改写，实际只会走到 deny 分支（契约 §5.4）。
		if a == ActionDeny {
			return "emitted_deny"
		}
		return "emitted_redact"
	case "cursor":
		// Cursor 不返回决策是否生效的回执，只能表达“已写出”。
		if a == ActionDeny {
			return "emitted_deny"
		}
		return "emitted_redact"
	case "kilocode":
		// Kilo 插件 API 不返回“决策已生效”回执；只能表达已写出，绝不声称 enforced。
		if a == ActionDeny {
			return "emitted_deny"
		}
		return "emitted_redact"
	case "openclaw":
		if a == ActionDeny {
			return "emitted_block"
		}
		return "emitted_rewrite"
	case "qoder", "qoder-cn":
		// Qoder 同样不回执 hook 决策是否生效，只能表达“已写出”。
		if a == ActionDeny {
			return "emitted_deny"
		}
		return "emitted_redact"
	case "workbuddy":
		// WorkBuddy 不回执 hook 决策是否生效，只能表达“已写出”，绝不声称 enforced。
		if a == ActionDeny {
			return "emitted_deny"
		}
		return "emitted_redact"
	case "deepseek-harness":
		// Harness 不向插件回执 guard/拒绝是否已生效；只能表达已写出。
		if a == ActionDeny {
			return "emitted_deny"
		}
		return "emitted_redact"
	default:
		return "not_applied"
	}
}

// redactionPlaceholderRE 匹配 DLP 生成的不可逆脱敏占位符
// （RedactionPlaceholder 的输出）。
var redactionPlaceholderRE = regexp.MustCompile(`\[已脱敏:[^\]]+\]`)

// ReplaceRedactionPlaceholders 把值中所有 DLP 占位符替换为策略提供的
// replacement，字符串、对象和数组递归处理，其他类型原样返回。
func ReplaceRedactionPlaceholders(v any, replacement string) any {
	switch t := v.(type) {
	case string:
		return redactionPlaceholderRE.ReplaceAllString(t, replacement)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = ReplaceRedactionPlaceholders(val, replacement)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = ReplaceRedactionPlaceholders(val, replacement)
		}
		return out
	default:
		return v
	}
}
