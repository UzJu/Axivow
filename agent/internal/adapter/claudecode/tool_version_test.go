package claudecode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Shape captured from Claude Code 2.1.329 with an Anthropic loopback fixture.
const toolVersionLine = `{"type":"assistant","sessionId":"session-a","version":"2.1.329","timestamp":"2026-12-04T17:59:43Z","message":{"content":[{"type":"tool_use","name":"Read","id":"toolu_fixture"}]}}`

func TestToolTranscriptVersionBinding(t *testing.T) {
	now := time.Date(2026, 12, 4, 17, 59, 44, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "session-a.jsonl")
	for _, tc := range []struct{ name, hook, tool, lines, want string }{
		{"live", "PostToolUse", "toolu_fixture", toolVersionLine + "\n", "2.1.329"},
		{"failure", "PostToolUseFailure", "toolu_fixture", toolVersionLine + "\n", "2.1.329"},
		{"resume", "SessionStart", "toolu_fixture", toolVersionLine + "\n", ""},
		{"missing tool", "PostToolUse", "", toolVersionLine + "\n", ""},
		{"wrong tool", "PostToolUse", "toolu_other", toolVersionLine + "\n", ""},
		{"wrong session", "PostToolUse", "toolu_fixture", strings.Replace(toolVersionLine, "session-a", "session-b", 1) + "\n", ""},
		{"old", "PostToolUse", "toolu_fixture", strings.Replace(toolVersionLine, "17:59:43", "17:58:43", 1) + "\n", ""},
		{"conflict", "PostToolUse", "toolu_fixture", toolVersionLine + "\n" + strings.Replace(toolVersionLine, "2.1.329", "2.1.330", 1) + "\n", ""},
		{"partial", "PostToolUse", "toolu_fixture", toolVersionLine, ""},
		{"outside tail", "PostToolUse", "toolu_fixture", toolVersionLine + "\n" + strings.Repeat("x", 256<<10) + "\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.lines), 0o600); err != nil {
				t.Fatal(err)
			}
			observation := HookEvent{HookEventName: tc.hook, SessionID: "session-a", TranscriptPath: path, ToolUseID: tc.tool}
			if version := toolTranscriptVersion(observation, now); version != tc.want {
				t.Fatalf("got %q, want %q", version, tc.want)
			}
		})
	}
}
