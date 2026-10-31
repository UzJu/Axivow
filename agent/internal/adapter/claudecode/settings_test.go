package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const exePath = "/usr/local/bin/axivow-agent"

func readHooks(t *testing.T, path string) map[string][]map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	raw, ok := root["hooks"]
	if !ok {
		return nil
	}
	var hooks map[string][]map[string]any
	if err := json.Unmarshal(mustJSON(raw), &hooks); err != nil {
		t.Fatal(err)
	}
	return hooks
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestInstallUninstallPreservesOtherSettings(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	original := `{"model":"claude-sonnet","hooks":{"Notification":[{"hooks":[{"type":"command","command":"/usr/bin/other-hook"}]}]},"otherKey":"value"}`
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	// 安装。
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	hooks := readHooks(t, settings)
	if len(hooks["PreToolUse"]) == 0 {
		t.Fatal("安装后 PreToolUse 缺少 Hook")
	}
	// 其他 Hook 保留。
	if len(hooks["Notification"]) == 0 {
		t.Fatal("安装覆盖了其他 Hook")
	}
	data, _ := os.ReadFile(settings)
	if !strings.Contains(string(data), "otherKey") || !strings.Contains(string(data), "value") {
		t.Fatal("安装丢失了其他设置字段")
	}
	// 备份已创建。
	backups, _ := filepath.Glob(settings + ".axivow.*.bak")
	if len(backups) == 0 {
		t.Fatal("安装未创建设置备份")
	}

	// 再次安装应幂等。
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml"); err != nil {
		t.Fatalf("重复 Install: %v", err)
	}

	// 卸载。
	if err := Uninstall(settings, exePath, "/etc/axivow/agent.yaml"); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	hooks = readHooks(t, settings)
	if len(hooks["PreToolUse"]) != 0 {
		t.Fatal("卸载后 PreToolUse 仍残留本 Agent 的 Hook")
	}
	// 其他 Hook 保留。
	if len(hooks["Notification"]) == 0 {
		t.Fatal("卸载误删了其他 Hook")
	}
}

func TestUninstallWithoutOwnHooksIsNoop(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	original := `{"hooks":{"Notification":[{"hooks":[{"type":"command","command":"/usr/bin/other-hook"}]}]}}`
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(settings, exePath, "/etc/axivow/agent.yaml"); err != nil {
		t.Fatalf("Uninstall(noop): %v", err)
	}
	data, _ := os.ReadFile(settings)
	if !strings.Contains(string(data), "other-hook") {
		t.Fatal("无本 Agent Hook 时卸载不应改动文件")
	}
}
