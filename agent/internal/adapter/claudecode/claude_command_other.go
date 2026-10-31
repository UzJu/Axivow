//go:build !windows

package claudecode

import (
	"context"
	"os/exec"
)

// platformClaudeCandidates appends the standard Unix install locations after
// the shared user-local candidates.
func platformClaudeCandidates(string) []string {
	return []string{"/opt/homebrew/bin/claude", "/usr/local/bin/claude", "/usr/bin/claude"}
}

// claudeCommandContext runs the resolved launcher directly on Unix platforms;
// shell scripts with an execute bit are handled by the kernel.
func claudeCommandContext(ctx context.Context, path string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, path, args...)
}
