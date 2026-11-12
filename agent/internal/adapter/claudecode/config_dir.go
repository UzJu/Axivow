package claudecode

import (
	"os"
	"path/filepath"
	"strings"
)

// ConfigDir resolves the Claude Code configuration directory for one home.
// CLAUDE_CONFIG_DIR is Claude Code's own contract and is honored only for the
// current user; scanning another user's home must not adopt the daemon's env.
// An empty home falls back to the current user's home directory.
func ConfigDir(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
			return filepath.Clean(dir)
		}
	}
	return filepath.Join(home, ".claude")
}
