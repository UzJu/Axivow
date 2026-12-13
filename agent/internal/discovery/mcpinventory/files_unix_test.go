//go:build unix

package mcpinventory

import "testing"

// useCurrentAccountForTest is a no-op on Unix: openOwnedConfig checks the
// home directory owner directly, so temp homes already work.
func useCurrentAccountForTest(t *testing.T) {
	t.Helper()
}
