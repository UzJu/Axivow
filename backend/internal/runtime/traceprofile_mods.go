package runtime

// claudeModsProfile maps the Claude Code Mods (plugin) event family. Mods is
// observe-only and has not been verified on a real installation, so every
// event is a point event: it must not open a second session/turn span next to
// the hook profile for the same session.
func claudeModsProfile() TraceProfile {
	names := []string{
		"turn.start", "turn.step", "turn.complete",
		"tool.call", "tool.check", "tool.describe",
		"session.start", "session.end", "session.compact",
		"session.append", "session.attach", "session.detach", "session.measure",
		"prompt.submit", "prompt.fill", "prompt.suggest", "prompt.edit",
		"prompt.context", "prompt.section", "prompt.attachment",
	}
	events := make([]ProfileEvent, 0, len(names))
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
		Fidelity:       "L1",
		Pairing: PairingStrategy{
			TurnBoundary:    "event_sequence",
			ToolPairing:     "none",
			SubagentPairing: "none",
		},
		Events: events,
	}
}
