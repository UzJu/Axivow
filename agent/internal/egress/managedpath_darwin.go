//go:build darwin

package egress

// DefaultManagedSettingsPath is Claude Code's macOS managed settings file.
func DefaultManagedSettingsPath() string {
	return "/Library/Application Support/ClaudeCode/managed-settings.json"
}
