package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/integration"
)

func TestAllUsersTargetsSkipsServiceAccountHome(t *testing.T) {
	base := t.TempDir()
	serviceHome := filepath.Join(base, "systemprofile")
	userHome := filepath.Join(base, "kye")
	for _, home := range []string{serviceHome, userHome} {
		if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		// PresenceChecker treats an existing settings.json as product evidence.
		if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got := allUsersTargets(integration.NewClaudeCode(), []string{serviceHome, userHome}, serviceHome)
	if len(got) != 1 || got[0] != userHome {
		t.Fatalf("目标 = %v，期望只保留 %s", got, userHome)
	}
}

func TestAllUsersTargetsKeepsInstallingAdminHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "admin")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := allUsersTargets(integration.NewClaudeCode(), []string{home}, "")
	if len(got) != 1 || got[0] != home {
		t.Fatalf("目标 = %v，期望保留管理员 home %s", got, home)
	}
}
