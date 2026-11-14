package egress

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func readSettings(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatalf("parse settings: %v", err)
	}
	return root
}

func denyEntries(root map[string]any) []string {
	permissions, _ := root["permissions"].(map[string]any)
	return stringSlice(permissions["deny"])
}

func TestConfigAdmissionMergesAndReverts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "managed-settings.json")
	statePath := filepath.Join(dir, "state.json")
	original := `{
  "permissions": {"deny": ["Bash(rm:*)"]},
  "env": {"KEEP": "1"}
}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := ApplyConfigAdmission(path, statePath, []string{"api.deepseek.com", "*.relay.example.com"})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.State != StatePartial {
		t.Fatalf("state = %s, want partial for wildcard", result.State)
	}
	root := readSettings(t, path)
	deny := denyEntries(root)
	if !containsString(deny, "Bash(rm:*)") || !containsString(deny, "WebFetch(domain:api.deepseek.com)") {
		t.Fatalf("deny = %v", deny)
	}
	if wildcard := "WebFetch(domain:*.relay.example.com)"; containsString(deny, wildcard) {
		t.Fatalf("wildcard must not be written: %v", deny)
	}
	if env, _ := root["env"].(map[string]any); env["KEEP"] != "1" {
		t.Fatalf("unrelated key lost: %+v", root)
	}

	if _, err := RevertConfigAdmission(path, statePath); err != nil {
		t.Fatalf("revert: %v", err)
	}
	root = readSettings(t, path)
	deny = denyEntries(root)
	if !containsString(deny, "Bash(rm:*)") || containsString(deny, "WebFetch(domain:api.deepseek.com)") {
		t.Fatalf("revert deny = %v", deny)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("state file not removed")
	}
}

func TestConfigAdmissionCreatesAndRemovesFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "managed-settings.json")
	statePath := filepath.Join(dir, "state.json")
	if _, err := ApplyConfigAdmission(path, statePath, []string{"api.example.com"}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("settings not created: %v", err)
	}
	if _, err := RevertConfigAdmission(path, statePath); err != nil {
		t.Fatalf("revert: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("created settings file not removed: %v", err)
	}
}

func TestConfigAdmissionRejectsInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "managed-settings.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyConfigAdmission(path, filepath.Join(dir, "state.json"), []string{"a.example.com"}); err == nil {
		t.Fatal("invalid JSON must be refused, not overwritten")
	}
}
