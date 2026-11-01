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
	}
	events := append([]ProfileEvent{}, intervals...)
	for _, name := range names {
		events = append(events, ProfileEvent{
			Name:     name,
			Role:     RolePoint,
			NodeKind: nodeKindEvent,
		})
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
