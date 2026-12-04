package runtime

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCodexStartupVersion(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name, session, version, want string
		age                          time.Duration
	}{
		{"instance-a", "session", "0.173.0", "0.173.0", time.Second},
		{"instance-b", "session", "0.174.0-alpha.2", "0.174.0-alpha.2", time.Second},
		{"wrong-session", "other", "0.174.0", "", time.Second},
		{"old-transcript", "session", "0.173.0", "", 2 * time.Minute},
		{"not-a-version", "session", "codex", "", time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "rollout.jsonl")
			line := fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"payload":{"id":%q,"cli_version":%q}}`, now.Add(-tc.age).Format(time.RFC3339Nano), tc.session, tc.version)
			if err := os.WriteFile(path, []byte(line+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if got := CodexStartupVersion(path, "session", now); got != tc.want {
				t.Fatalf("version = %q, want %q", got, tc.want)
			}
		})
	}
}
