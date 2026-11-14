//go:build windows

package egress

// DefaultManagedSettingsPath is Claude Code's Windows managed settings file.
func DefaultManagedSettingsPath() string {
	return `C:\Program Files\ClaudeCode\managed-settings.json`
}
