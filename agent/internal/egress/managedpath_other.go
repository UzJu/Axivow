//go:build !darwin && !linux && !windows

package egress

// DefaultManagedSettingsPath is unknown on this platform.
func DefaultManagedSettingsPath() string { return "" }
