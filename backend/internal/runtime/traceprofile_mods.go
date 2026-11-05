package runtime

// claudeModsProfile maps the Claude Code Mods (plugin) event family. Mods is
// observe-only and not verified on a real installation, but a session may
// contain Mods events only (for example an IDE session without Settings Hooks).
// It therefore declares session/turn intervals; IntervalProfileID prevents it
// from opening a second tree when Hook events dominate the same session.
func claudeModsProfile() TraceProfile {
	intervals := []ProfileEvent{
		{Name: "session.start", Role: RoleSessionStart, PairWith: "session.end", NodeKind: nodeKindSession},
		{Name: "session.end", Role: RoleSessionEnd, NodeKind: nodeKindSession},
		{Name: "turn.start", Role: RoleTurnStart, PairWith: "turn.complete", NodeKind: nodeKindTurn},
		{Name: "turn.complete", Role: RoleTurnEnd, EndStatus: "ok", NodeKind: nodeKindTurn},
	}
	names := []string{
		"turn.step",
		"tool.call", "tool.check", "tool.describe",
		"session.compact", "session.append", "session.attach", "session.detach", "session.measure",
		"prompt.submit", "prompt.fill", "prompt.suggest", "prompt.edit",
		"prompt.context", "prompt.section", "prompt.attachment",
		// Agent 已把 prompt.submit 规范化为 ModsPromptSubmit 上报；同时登记
		// 存量事件名，避免历史会话在回放/执行图中消失。
		"ModsPromptSubmit",
	}
	events := append([]ProfileEvent{}, intervals...)
	for _, name := range names {
		events = append(events, ProfileEvent{
			Name:     name,
			Role:     RolePoint,
			NodeKind: nodeKindEvent,
		})
	}
	// Mods 只保留 prompt 元数据；正文仍需从已脱敏的 native_payload 投影，
	// 因此这里声明用户消息角色，由对话投影决定正文可见性。
	for i := range events {
		if events[i].Name == "prompt.submit" || events[i].Name == "ModsPromptSubmit" {
			events[i].MessageRole = MessageRoleUser
		}
	}
	return TraceProfile{
		ID:             "claude-code-mods",
		AgentProduct:   "claude-code",
		HookSurface:    "plugin",
		Family:         "mods",
		ProfileVersion: "v0",
		Verified:       false,
		Fidelity:       "L2",
		PointFallback:  true,
		Pairing: PairingStrategy{
			TurnBoundary:    "event_sequence",
			ToolPairing:     "none",
			SubagentPairing: "none",
		},
		Events: events,
	}
}
