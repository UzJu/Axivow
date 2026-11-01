package workbuddy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	return root
}

// assertHandlerCount 统计某事件下所有分组中的 handler 总数。
func assertHandlerCount(t *testing.T, root map[string]any, event string, want int) {
	t.Helper()
	got := 0
	hooks, _ := root["hooks"].(map[string]any)
	groups, _ := hooks[event].([]any)
	for _, g := range groups {
		group, _ := g.(map[string]any)
		handlers, _ := group["hooks"].([]any)
		got += len(handlers)
	}
	if got != want {
		t.Fatalf("%s handler 数 = %d，期望 %d", event, got, want)
	}
}

func TestInstallPreservesUserHooksAndTopLevelKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	original := `{
  "theme": "dark",
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "user-guard.sh"}]}
    ]
  }
}`
	writeFile(t, path, original)
	if err := InstallSettings(path, "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
		t.Fatal(err)
	}
	root := readJSON(t, path)
	if root["theme"] != "dark" {
		t.Fatalf("top-level key lost: %v", root)
	}
	assertHandlerCount(t, root, "PreToolUse", 2) // 用户 1 + Axivow 1
}

func TestInstallIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, "{}")
	for i := 0; i < 3; i++ {
		if err := InstallSettings(path, "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
			t.Fatal(err)
		}
	}
	assertHandlerCount(t, readJSON(t, path), "PreToolUse", 1)
}

func TestUninstallRemovesOnlyOwnedHandlers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"user-guard.sh"}]}]}}`)
	if err := InstallSettings(path, "/opt/axivow-agent", "/etc/axivow/agent.yaml", 10); err != nil {
		t.Fatal(err)
	}
	if err := UninstallSettings(path, "/opt/axivow-agent", "/etc/axivow/agent.yaml"); err != nil {
		t.Fatal(err)
	}
	assertHandlerCount(t, readJSON(t, path), "PreToolUse", 1)
}

func TestDisableAllHooksReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, `{"disableAllHooks":true}`)
	err := EnsureHooksAllowed(path)
	var disabled *HooksDisabledError
	if !errors.As(err, &disabled) {
		t.Fatalf("want HooksDisabledError, got %v", err)
	}
}
