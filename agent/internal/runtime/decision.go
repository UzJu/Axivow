package runtime

// DecisionLabelsFor 把一次决策映射为事件记录里的 action 与 execution_status。
//
// action 描述 Axivow 做出的决定，各产品一致：denied，未执行时为 would_block，
// 无命中为 detected。execution_status 描述该决定走到了哪一步：Claude Code
// 使用 enforced；Codex、Kilo Code、WorkBuddy、Cline、Hermes 等不回执 hook
// 决策是否生效，只能表达“已写出”，因此使用 emitted_deny，绝不声称 enforced。
// 未执行的决定与未知产品一律 not_applied，不声称已生效。
func DecisionLabelsFor(product string, d Decision) (action, execStatus string) {
	switch d.Action {
	case ActionDeny:
		return "denied", emissionStatus(product)
	}
	if d.WouldAction == ActionDeny {
		return "would_block", "not_applied"
	}
	return "detected", "not_applied"
}

// DecisionLabels 是 DecisionLabelsFor 的 Claude Code 默认包装，保持既有调用方
// 与已发布标签不变。
func DecisionLabels(d Decision) (action, execStatus string) {
	return DecisionLabelsFor("claude-code", d)
}

// emissionStatus 返回已执行 deny 决定在事件记录中的 execution_status。
func emissionStatus(product string) string {
	switch product {
	case "claude-code":
		return "enforced"
	case "codex":
		// Codex 不回执 hook 决策是否生效，只能表达“已写出”。
		return "emitted_deny"
	case "cursor":
		// Cursor 不返回决策是否生效的回执，只能表达“已写出”。
		return "emitted_deny"
	case "kilocode":
		// Kilo 插件 API 不返回“决策已生效”回执；只能表达已写出，绝不声称 enforced。
		return "emitted_deny"
	case "cline":
		// Cline 同样不回执 hook 决策是否生效，只能表达“已写出”。
		return "emitted_deny"
	case "hermes":
		// Hermes shell hook 不向进程回执“决策已生效”；stdout block 只能表达
		// 已写出，绝不声称 enforced。
		return "emitted_deny"
	case "openclaw":
		return "emitted_block"
	case "qoder", "qoder-cn":
		// Qoder 同样不回执 hook 决策是否生效，只能表达“已写出”。
		return "emitted_deny"
	case "workbuddy":
		// WorkBuddy 不回执 hook 决策是否生效，只能表达“已写出”，绝不声称 enforced。
		return "emitted_deny"
	case "deepseek-harness", "antigravity":
		// Harness 不向插件回执 guard/拒绝是否已生效；只能表达已写出。
		return "emitted_deny"
	default:
		return "not_applied"
	}
}
