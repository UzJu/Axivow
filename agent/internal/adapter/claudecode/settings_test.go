package claudecode

import (
	"encoding/json"
	"errors"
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
	b, _ := json.Marshal(raw)
	var hooks map[string][]map[string]any
	if err := json.Unmarshal(b, &hooks); err != nil {
		t.Fatal(err)
	}
	return hooks
}

func countManaged(t *testing.T, hooks map[string][]map[string]any, event string) int {
	t.Helper()
	n := 0
	for _, group := range hooks[event] {
		handlers, _ := group["hooks"].([]any)
		for _, h := range handlers {
			m, _ := h.(map[string]any)
			cmd, _ := m["command"].(string)
			if strings.Contains(cmd, ManagedHookMarker) {
				n++
			}
		}
	}
	return n
}

func managedCommand(t *testing.T, hooks map[string][]map[string]any, event string) string {
	t.Helper()
	for _, group := range hooks[event] {
		handlers, _ := group["hooks"].([]any)
		for _, h := range handlers {
			m, _ := h.(map[string]any)
			cmd, _ := m["command"].(string)
			if strings.Contains(cmd, ManagedHookMarker) {
				return cmd
			}
		}
	}
	return ""
}

func TestInstallUninstallPreservesOtherSettings(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	original := `{"model":"claude-sonnet","hooks":{"Notification":[{"hooks":[{"type":"command","command":"/usr/bin/other-hook"}]}]},"otherKey":"value"}`
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Install(settings, exePath, "/etc/axivow/agent.yaml"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	hooks := readHooks(t, settings)
	if countManaged(t, hooks, "PreToolUse") != 1 {
		t.Fatal("安装后 PreToolUse 应恰好有 1 个 Axivow Hook")
	}
	if len(hooks["Notification"]) == 0 {
		t.Fatal("安装覆盖了其他 Hook")
	}
	data, _ := os.ReadFile(settings)
	if !strings.Contains(string(data), "otherKey") {
		t.Fatal("安装丢失了其他设置字段")
	}
	if backups, _ := filepath.Glob(settings + ".axivow.*.bak"); len(backups) == 0 {
		t.Fatal("安装未创建设置备份")
	}

	// 幂等：再次安装不产生重复。
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml"); err != nil {
		t.Fatalf("重复 Install: %v", err)
	}
	if n := countManaged(t, readHooks(t, settings), "PreToolUse"); n != 1 {
		t.Fatalf("重复安装后 PreToolUse Axivow Hook 数 = %d", n)
	}

	// 升级场景：可执行文件与配置路径都变化，应原地更新而不是新增。
	if err := Install(settings, "/opt/axivow/versions/0.2.0/axivow-agent", "/etc/axivow/agent-v2.yaml"); err != nil {
		t.Fatalf("升级后 Install: %v", err)
	}
	hooks = readHooks(t, settings)
	if n := countManaged(t, hooks, "PreToolUse"); n != 1 {
		t.Fatalf("升级后应仍只有 1 个 Axivow Hook，实际 %d", n)
	}
	if cmd := managedCommand(t, hooks, "PreToolUse"); !strings.Contains(cmd, "/opt/axivow/versions/0.2.0") {
		t.Fatalf("升级后命令未指向新版本: %s", cmd)
	}

	// 卸载：移除 Axivow Hook 与自有备份，保留其他 Hook。
	if err := Uninstall(settings, "/opt/axivow/versions/0.2.0/axivow-agent", "/etc/axivow/agent-v2.yaml"); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	hooks = readHooks(t, settings)
	if n := countManaged(t, hooks, "PreToolUse"); n != 0 {
		t.Fatalf("卸载后仍残留 %d 个 Axivow Hook", n)
	}
	if len(hooks["Notification"]) == 0 {
		t.Fatal("卸载误删了其他 Hook")
	}
	if backups, _ := filepath.Glob(settings + ".axivow.*.bak"); len(backups) != 0 {
		t.Fatalf("卸载后仍残留 Axivow 备份: %v", backups)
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

func TestInstallRejectsDisabledHooks(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"disableAllHooks":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Install(settings, exePath, "/etc/axivow/agent.yaml")
	var disabled *HooksDisabledError
	if !errors.As(err, &disabled) {
		t.Fatalf("disableAllHooks 时应返回 HooksDisabledError，实际 %v", err)
	}
}

func TestInstallDeduplicatesLegacyHooks(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	legacy := `{"hooks":{"PreToolUse":[{"matcher":"*","hooks":[
		{"type":"command","command":"AXIVOW_MANAGED_HOOK=1 '/old/axivow-agent' hook --agent claude-code --event PreToolUse"},
		{"type":"command","command":"AXIVOW_MANAGED_HOOK=1 '/older/axivow-agent' hook --agent claude-code --event PreToolUse"}
	]}]}}`
	if err := os.WriteFile(settings, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml"); err != nil {
		t.Fatal(err)
	}
	if n := countManaged(t, readHooks(t, settings), "PreToolUse"); n != 1 {
		t.Fatalf("遗留重复 Hook 未被去重，剩余 %d", n)
	}
}
