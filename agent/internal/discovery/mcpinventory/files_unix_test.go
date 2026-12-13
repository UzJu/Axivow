//go:build unix

package mcpinventory

import "testing"

// allowTestConfigOpen is a no-op on Unix: openOwnedConfig checks the home
// directory owner directly, which already works for temp homes.
func allowTestConfigOpen(t *testing.T) {
	t.Helper()
}
