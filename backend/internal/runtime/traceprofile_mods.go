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
		// Agent 把 turn.start/turn.complete 规范化为 ModsTurnStart/ModsTurnComplete
		// 上报；原始名作为存量会话兼容继续保留。
		{Name: "turn.start", Role: RoleTurnStart, PairWith: "turn.complete", NodeKind: nodeKindTurn},
		{Name: "turn.complete", Role: RoleTurnEnd, EndStatus: "ok", NodeKind: nodeKindTurn},
		{Name: "ModsTurnStart", Role: RoleTurnStart, PairWith: "ModsTurnComplete", NodeKind: nodeKindTurn},
		{Name: "ModsTurnComplete", Role: RoleTurnEnd, EndStatus: "ok", NodeKind: nodeKindTurn},
	}
	// Agent 对 tool.*、turn.*、agent.spawn、session.usage 与 prompt.* 事件做了
	// 名称规范化（见 agent/internal/modsbridge/normalize.go）。Profile 必须
	// 同时声明规范化名和原始名：规范化名是当前真实写入 runtime_events 的
	// native_event_name，原始名只用于存量会话回放。漏掉规范化名会让真实
	// Mods 事件全部落入“尚未识别”。
	names := []string{
		// 规范化后的事件名（当前 Agent 上报值）。
		"ModsToolCall", "ModsToolCheck", "ModsToolDescribe",
		"ModsTurnStep", "ModsAgentSpawn", "ModsSessionUsage",
		"ModsPromptSubmit", "ModsPromptFill", "ModsPromptSuggest", "ModsPromptEdit",
		"ModsPromptAutocomplete", "ModsPromptCompose", "ModsPromptSection",
		"ModsPromptContext", "ModsPromptAttachment", "ModsPromptMention", "ModsPromptRead",
		// 原始事件名（存量会话兼容）。
		"turn.step",
		"tool.call", "tool.check", "tool.describe",
		"session.compact", "session.append", "session.attach", "session.detach", "session.measure",
		"prompt.submit", "prompt.fill", "prompt.suggest", "prompt.edit",
		"prompt.context", "prompt.section", "prompt.attachment",
		// 未做名称规范化的官方事件按原样上报，Profile 逐项登记，保证任何已
		// 注册的 Mods 事件都进入事件目录而不是“尚未识别”。
		"prompt.autocomplete", "prompt.compose", "prompt.mention", "prompt.read",
		"skill.prompt", "attribution.text",
		"command.run", "command.describe", "command.register", "command.list",
		"config.set", "config.describe", "config.list", "settings.read",
		"session.receive", "session.send", "session.messages", "session.cwd",
		"session.root", "session.model", "session.turns", "session.id", "session.repo",
		"session.surfaces", "session.version", "session.authorize",
		"agent.offer", "agent.register", "agent.list",
		"tool.register", "tool.list", "turn.abort",
		"plugin.register", "telemetry.log", "telemetry.mark",
		"fs.read", "fs.write", "fs.exists", "fs.stat", "fs.list", "fs.ancestors",
		"process.run", "process.spawn", "http.fetch",
		"model.complete", "model.fork", "model.classify",
		"mcp.call", "mcp.connect",
		"store.get", "store.set", "store.delete", "store.keys",
		"env.get", "env.set", "state.get", "state.set",
		"clock.now", "clock.sleep", "clock.after", "clock.every",
		"ui.render", "ui.resolve", "ui.press", "ui.input", "ui.select", "ui.focus",
		"ui.scroll", "ui.close", "ui.message", "ui.fault", "ui.invalidate", "ui.open",
		"ui.panes", "ui.toast", "ui.notify", "ui.status", "ui.log", "ui.notice",
		"ui.copy", "ui.selection", "ui.blit",
		"audio.play", "audio.speak",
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
