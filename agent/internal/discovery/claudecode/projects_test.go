package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeProjectWorkspacesUsesRecordedProjects(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, "code", "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(home, "code", "missing")
	payload, err := json.Marshal(map[string]any{
		"projects": map[string]any{
			project: map[string]any{"allowedTools": []string{}},
			missing: map[string]any{},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), payload, 0o600); err != nil {
		t.Fatal(err)
	}

	got := claudeProjectWorkspaces(home)
	if len(got) != 1 || got[0] != project {
		t.Fatalf("projects = %v, want only the existing project", got)
	}

	merged := mergeWorkspaces(home, []string{home}, got)
	if len(merged) != 1 || merged[0] != project {
		t.Fatalf("merged = %v, want home excluded and project kept", merged)
	}
}
