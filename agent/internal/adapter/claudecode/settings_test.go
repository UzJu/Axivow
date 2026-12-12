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

func TestWindowsHookCommandMatchesClaudeCodeShell(t *testing.T) {
	const bare = `"C:\Program Files\Axivow\axivow-agent.exe" hook --config "C:\ProgramData\Axivow\agent.yaml" --agent claude-code --event SessionStart --managed-by axivow`
	original := gitBashPaths
	defer func() { gitBashPaths = original }()

	// 无 Git Bash：Claude Code 用 PowerShell 5.1 执行 shell 形式 Hook。
	// 引号路径开头和 cmd 的 `set ... && ...` 都会解析失败，必须用调用运算符 `&`。
	gitBashPaths = []string{filepath.Join(t.TempDir(), "missing", "bash.exe")}
	command := windowsHookCommand(
		`C:\Program Files\Axivow\axivow-agent.exe`,
		`C:\ProgramData\Axivow\agent.yaml`,
		"SessionStart",
	)
	if strings.Contains(command, "&&") || strings.Contains(command, "set ") {
		t.Fatalf("Windows Hook 不应使用 cmd.exe 语法: %s", command)
	}
	if want := "& " + bare; command != want {
		t.Fatalf("无 Git Bash 时 Hook 命令 = %q，期望 %q", command, want)
	}

	// 有 Git Bash：Claude Code 走 bash，行首 `&` 会被当成后台运算符。
	bash := filepath.Join(t.TempDir(), "bash.exe")
	if err := os.WriteFile(bash, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	gitBashPaths = []string{bash}
	if command := windowsHookCommand(
		`C:\Program Files\Axivow\axivow-agent.exe`,
		`C:\ProgramData\Axivow\agent.yaml`,
		"SessionStart",
	); command != bare {
		t.Fatalf("有 Git Bash 时 Hook 命令 = %q，期望 %q", command, bare)
	}
}

func TestIsAxivowHookCommandRecognizesBothMarkers(t *testing.T) {
	cases := []struct {
		command string
		want    bool
	}{
		{`AXIVOW_MANAGED_HOOK=1 '/usr/local/bin/axivow-agent' hook --agent claude-code --event Stop`, true},
		{`"C:\Axivow\axivow-agent.exe" hook --config "C:\Axivow\agent.yaml" --agent claude-code --event Stop --managed-by axivow`, true},
		{`& "C:\Axivow\axivow-agent.exe" hook --config "C:\Axivow\agent.yaml" --agent claude-code --event Stop --managed-by axivow`, true},
		{`"C:\tools\other.exe" hook --agent claude-code --event Stop`, false},
	}
	for _, tc := range cases {
		if got := isAxivowHookCommand(tc.command); got != tc.want {
			t.Fatalf("isAxivowHookCommand(%q) = %v，期望 %v", tc.command, got, tc.want)
		}
	}
}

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
			if isAxivowHookCommand(cmd) {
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
			if isAxivowHookCommand(cmd) {
				return cmd
			}
		}
	}
	return ""
}

// TestInstallToolEventsMatchAllTools 固定工具事件的匹配语义。Claude Code
// 官方 hooks 文档规定 matcher 为 "*"、空串或省略时匹配全部工具；PostToolUseFailure
// 与 PreToolUse/PostToolUse 一样按 tool_name 过滤。这里防止未来把 matcher
// 收窄成单个工具名，导致失败回执被静默漏采。
func TestInstallToolEventsMatchAllTools(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	hooks := readHooks(t, settings)
	for _, event := range []string{"PreToolUse", "PostToolUse", "PostToolUseFailure"} {
		found := false
		for _, group := range hooks[event] {
			handlers, _ := group["hooks"].([]any)
			for _, h := range handlers {
				handler, _ := h.(map[string]any)
				cmd, _ := handler["command"].(string)
				if !isAxivowHookCommand(cmd) {
					continue
				}
				found = true
				if matcher, ok := group["matcher"]; ok {
					if text, _ := matcher.(string); text != "*" && text != "" {
						t.Errorf("%s 的 Axivow matcher = %q，会漏掉其他工具", event, text)
					}
				}
			}
		}
		if !found {
			t.Errorf("%s 未安装 Axivow Hook", event)
		}
	}
}

func TestInstallUninstallPreservesOtherSettings(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	original := `{"model":"claude-sonnet","hooks":{"Notification":[{"hooks":[{"type":"command","command":"/usr/bin/other-hook"}]}]},"otherKey":"value"}`
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0"); err != nil {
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
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0"); err != nil {
		t.Fatalf("重复 Install: %v", err)
	}
	if n := countManaged(t, readHooks(t, settings), "PreToolUse"); n != 1 {
		t.Fatalf("重复安装后 PreToolUse Axivow Hook 数 = %d", n)
	}

	// 升级场景：可执行文件与配置路径都变化，应原地更新而不是新增。
	if err := Install(settings, "/opt/axivow/versions/0.2.0/axivow-agent", "/etc/axivow/agent-v2.yaml", "2.1.0"); err != nil {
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
	err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0")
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
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0"); err != nil {
		t.Fatal(err)
	}
	if n := countManaged(t, readHooks(t, settings), "PreToolUse"); n != 1 {
		t.Fatalf("遗留重复 Hook 未被去重，剩余 %d", n)
	}
}

func TestInstallRejectsAllowManagedHooksOnly(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"allowManagedHooksOnly":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0")
	var disabled *HooksDisabledError
	if !errors.As(err, &disabled) {
		t.Fatalf("allowManagedHooksOnly 时应返回 HooksDisabledError，实际 %v", err)
	}
}

func TestInstallRegistersFileChangedLiteralMatcher(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0"); err != nil {
		t.Fatal(err)
	}
	groups := readHooks(t, settings)["FileChanged"]
	if len(groups) != 1 {
		t.Fatalf("FileChanged 应恰好注册 1 个组，实际 %d", len(groups))
	}
	if matcher, _ := groups[0]["matcher"].(string); matcher != fileChangedMatcher {
		t.Fatalf("FileChanged matcher = %q，期望 %q", matcher, fileChangedMatcher)
	}
	if n := countManaged(t, readHooks(t, settings), "FileChanged"); n != 1 {
		t.Fatalf("FileChanged Axivow Hook 数 = %d", n)
	}
}

func TestInstallRepairsFileChangedWithoutMatcher(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	legacy := `{"hooks":{"FileChanged":[{"hooks":[
		{"type":"command","command":"AXIVOW_MANAGED_HOOK=1 '/old/axivow-agent' hook --agent claude-code --event FileChanged"}
	]}]}}`
	if err := os.WriteFile(settings, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0"); err != nil {
		t.Fatal(err)
	}
	groups := readHooks(t, settings)["FileChanged"]
	if len(groups) != 1 {
		t.Fatalf("修复后应只有 1 个 FileChanged 组，实际 %d", len(groups))
	}
	if matcher, _ := groups[0]["matcher"].(string); matcher != fileChangedMatcher {
		t.Fatalf("修复后 matcher = %q，期望 %q", matcher, fileChangedMatcher)
	}
}

func TestSettingsPathHonorsClaudeConfigDir(t *testing.T) {
	home := t.TempDir()
	setCurrentUserHome(t, home)
	configDir := filepath.Join(home, "custom-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	want := filepath.Join(configDir, "settings.json")
	if got := SettingsPath(""); got != want {
		t.Fatalf("SettingsPath(\"\") = %q，期望 %q", got, want)
	}
	// 当前用户的 home：Claude Code 用 CLAUDE_CONFIG_DIR 替换 ~/.claude。
	if got := SettingsPath(home); got != want {
		t.Fatalf("SettingsPath(home) = %q，期望 %q", got, want)
	}
}

func TestSettingsPathIgnoresConfigDirForOtherUsers(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/tmp/axivow-other-user-claude")
	other := t.TempDir()
	// 其他用户的 home 必须读该用户自己的 .claude，不能落到守护进程的环境目录。
	want := filepath.Join(other, ".claude", "settings.json")
	if got := SettingsPath(other); got != want {
		t.Fatalf("SettingsPath(other home) = %q，期望 %q", got, want)
	}
}

func TestInstallTargetsClaudeConfigDir(t *testing.T) {
	configDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	settings := SettingsPath("")
	if err := Install(settings, exePath, "/etc/axivow/agent.yaml", "2.1.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(configDir, "settings.json")); err != nil {
		t.Fatalf("安装未写入 CLAUDE_CONFIG_DIR: %v", err)
	}
	if n := countManaged(t, readHooks(t, settings), "PreToolUse"); n != 1 {
		t.Fatalf("CLAUDE_CONFIG_DIR 中 Axivow Hook 数 = %d", n)
	}
}

func TestHooksNeedInstallDetectsMissingAndStaleEntries(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	configPath := filepath.Join(dir, ".axivow", "agent.yaml")

	if !HooksNeedInstall(settings, exePath, configPath, "2.1.0") {
		t.Fatalf("缺少 settings.json 时应判定需要安装")
	}
	if err := manageHooks(settings, exePath, configPath, "2.1.0", true); err != nil {
		t.Fatalf("manageHooks install: %v", err)
	}
	if HooksNeedInstall(settings, exePath, configPath, "2.1.0") {
		t.Fatalf("完整安装后不应判定需要重装")
	}

	// 删除一个受管事件后必须触发重装。
	data, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	hooks, _ := root["hooks"].(map[string]any)
	delete(hooks, "PreToolUse")
	trimmed, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, trimmed, 0o600); err != nil {
		t.Fatal(err)
	}
	if !HooksNeedInstall(settings, exePath, configPath, "2.1.0") {
		t.Fatalf("删除 PreToolUse 后应判定需要重装")
	}

	// 配置路径漂移（升级/迁移）同样触发重装。
	if err := manageHooks(settings, exePath, configPath, "2.1.0", true); err != nil {
		t.Fatal(err)
	}
	if !HooksNeedInstall(settings, exePath, configPath+".old", "2.1.0") {
		t.Fatalf("Hook 指向旧配置路径时应判定需要重装")
	}

	// 损坏 JSON 不能当作已安装。
	if err := os.WriteFile(settings, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !HooksNeedInstall(settings, exePath, configPath, "2.1.0") {
		t.Fatalf("损坏的 settings.json 应判定需要重装")
	}
}
