//go:build linux

package egress

// DefaultManagedSettingsPath is Claude Code's Linux managed settings file.
func DefaultManagedSettingsPath() string {
	return "/etc/claude-code/managed-settings.json"
}
