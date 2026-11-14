//go:build !darwin && !linux

package egress

// ProcessPath is unavailable on this platform; process-scoped rules therefore
// never match and the proxy reports no attribution.
func ProcessPath(_ int) string { return "" }
