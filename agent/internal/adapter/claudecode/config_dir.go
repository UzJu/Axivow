package claudecode

import (
	"os"
	"path/filepath"
	"strings"
)

// ConfigDir resolves the Claude Code configuration directory for one home.
// CLAUDE_CONFIG_DIR is Claude Code's own contract and is honored only for the
// current user; scanning another user's home must not adopt the daemon's env.
// Claude Code moves .claude.json with this directory; use ConfigJSONPath for
// that file. An empty home falls back to the current user's home directory.
func ConfigDir(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if dir := configDirEnv(home); dir != "" {
		return dir
	}
	return filepath.Join(home, ".claude")
}

// ConfigJSONPath resolves the user-level .claude.json for one home. With
// CLAUDE_CONFIG_DIR set for the current user Claude Code moves .claude.json
// into that directory; without it the file stays at the home root, next to
// ~/.claude rather than inside it.
func ConfigJSONPath(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if dir := configDirEnv(home); dir != "" {
		return filepath.Join(dir, ".claude.json")
	}
	return filepath.Join(home, ".claude.json")
}

// configDirEnv returns CLAUDE_CONFIG_DIR when it applies to home: the env is
// only meaningful for the current user's configuration.
func configDirEnv(home string) string {
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
			return filepath.Clean(dir)
		}
	}
	return ""
}
