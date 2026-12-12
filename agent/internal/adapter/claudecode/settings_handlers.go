package claudecode

import (
	"encoding/json"
	"slices"
)

const preSkillShellCommand = "PreSkillShellCommand"

func settingsEvents() []string {
	return append(slices.Clone(managedEvents), preSkillShellCommand, "WorktreeCreate", "WorktreeRemove")
}

func settingsEventSupported(event, version string) bool {
	switch event {
	case "WorktreeCreate", "WorktreeRemove":
		// Registering either command overrides native Git handling. A
		// passive observer cannot implement that replacement contract.
		return false
	case preSkillShellCommand:
		order, ok := compareVersions(version, "2.1.332")
		return ok && order >= 0
	default:
		return true
	}
}

type settingsHook struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

func desiredSettingsHook(exePath, configPath, event, version, platform string) settingsHook {
	if order, ok := compareVersions(version, "2.1.207"); platform == "windows" && ok && order >= 0 {
		return settingsHook{
			Type: "command", Command: exePath,
			Args: []string{"hook", "--config", configPath, "--agent", "claude-code", "--event", event, "--managed-by", "axivow"},
		}
	}
	return settingsHook{Type: "command", Command: hookCommand(exePath, configPath, event)}
}

func (h settingsHook) owned() bool {
	if h.Type != "command" && h.Type != "" {
		return false
	}
	if h.Args == nil {
		return isAxivowHookCommand(h.Command)
	}
	return len(h.Args) >= 3 && h.Args[0] == "hook" &&
		slices.Equal(h.Args[len(h.Args)-2:], []string{"--managed-by", "axivow"})
}

func (h settingsHook) matches(other settingsHook) bool {
	return h.Type == other.Type && h.Command == other.Command &&
		(h.Args == nil) == (other.Args == nil) && slices.Equal(h.Args, other.Args)
}

func settingsMatcherMatches(event, matcher string) bool {
	return event != "FileChanged" || matcher == fileChangedMatcher
}

type settingsGroup struct {
	Matcher string         `json:"matcher,omitempty"`
	Hooks   []settingsHook `json:"hooks"`
}

func parseSettingsHooks(data []byte) (map[string][]settingsGroup, error) {
	var root struct {
		Hooks map[string][]settingsGroup `json:"hooks"`
	}
	err := json.Unmarshal(data, &root)
	return root.Hooks, err
}

// reconcileEvent updates the first eligible managed handler, removes stale
// duplicates, and leaves user handlers and unknown settings fields intact.
func reconcileEvent(groups []json.RawMessage, want settingsHook, event string, install bool) ([]json.RawMessage, bool, error) {
	out := make([]json.RawMessage, 0, len(groups))
	changed, found := false, false
	for _, raw := range groups {
		var group map[string]json.RawMessage
		if err := json.Unmarshal(raw, &group); err != nil {
			return nil, false, err
		}
		var meta struct {
			Matcher string            `json:"matcher"`
			Hooks   []json.RawMessage `json:"hooks"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil {
			return nil, false, err
		}

		kept := make([]json.RawMessage, 0, len(meta.Hooks))
		groupChanged := false
		for _, handler := range meta.Hooks {
			var current settingsHook
			if err := json.Unmarshal(handler, &current); err != nil {
				return nil, false, err
			}
			if !current.owned() {
				kept = append(kept, handler)
				continue
			}
			if !install || found || !settingsMatcherMatches(event, meta.Matcher) {
				groupChanged = true
				continue
			}
			found = true
			if !current.matches(want) {
				updated, err := replaceSettingsCommand(handler, want)
				if err != nil {
					return nil, false, err
				}
				handler, groupChanged = updated, true
			}
			kept = append(kept, handler)
		}
		if groupChanged {
			changed = true
			if len(kept) == 0 {
				continue
			}
			group["hooks"] = mustJSON(kept)
			raw = mustJSON(group)
		}
		out = append(out, raw)
	}
	if install && !found {
		group := settingsGroup{Hooks: []settingsHook{want}}
		switch event {
		case "PreToolUse", "PostToolUse":
			group.Matcher = "*"
		case "FileChanged":
			group.Matcher = fileChangedMatcher
		}
		out = append(out, mustJSON(group))
		changed = true
	}
	return out, changed, nil
}

func replaceSettingsCommand(raw json.RawMessage, want settingsHook) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	fields["type"] = mustJSON(want.Type)
	fields["command"] = mustJSON(want.Command)
	if want.Args == nil {
		delete(fields, "args")
	} else {
		fields["args"] = mustJSON(want.Args)
	}
	return mustJSON(fields), nil
}
