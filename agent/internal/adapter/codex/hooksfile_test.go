package codex

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const userHooksJSON = `{
  "description": "用户自己的 hooks",
  "unknownField": {"owner": "user"},
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {"type": "command", "command": "/usr/local/bin/user-hook", "timeout": 5}
        ]
      }
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "user-stop-hook"}]}
    ],
    "FutureEvent": [
      {"hooks": [{"type": "command", "command": "future-hook"}]}
    ]
  }
}
`

func writeHooksFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readDoc(t *testing.T, path string) *hooksDocument {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := parseHooksDocument(data)
	if err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}
	return doc
}

func managedFor(t *testing.T, doc *hooksDocument, event string) []hookHandler {
	t.Helper()
	handlers, err := managedHandlers(doc.hooks[event])
	if err != nil {
		t.Fatalf("读取 %s 自有 handler: %v", event, err)
	}
	out := make([]hookHandler, 0, len(handlers))
	for _, raw := range handlers {
		var handler hookHandler
		if err := json.Unmarshal(raw, &handler); err != nil {
			t.Fatal(err)
		}
		out = append(out, handler)
	}
	return out
}

func groupCommands(t *testing.T, doc *hooksDocument, event string) []string {
	t.Helper()
	var commands []string
	for _, rawGroup := range doc.hooks[event] {
		group, err := parseGroup(rawGroup)
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range group.handlers {
			var handler hookHandler
			if err := json.Unmarshal(raw, &handler); err != nil {
				t.Fatal(err)
			}
			commands = append(commands, handler.Command)
		}
	}
	return commands
}

func TestInstallHooksPreservesUserEntriesAndDescription(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	writeHooksFile(t, path, userHooksJSON)

	if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	doc := readDoc(t, path)

	if got := strings.TrimSpace(string(doc.top["description"])); got != `"用户自己的 hooks"` {
		t.Fatalf("description 被改写: %s", got)
	}
	var unknown map[string]string
	if err := json.Unmarshal(doc.top["unknownField"], &unknown); err != nil || unknown["owner"] != "user" {
		t.Fatalf("未知顶层字段未保留: %s (%v)", doc.top["unknownField"], err)
	}
	preCommands := groupCommands(t, doc, "PreToolUse")
	if len(preCommands) != 2 {
		t.Fatalf("PreToolUse handler 数 = %d，期望用户条目 + 自有条目: %v", len(preCommands), preCommands)
	}
	if preCommands[0] != "/usr/local/bin/user-hook" {
		t.Fatalf("用户 PreToolUse 条目被改写: %v", preCommands)
	}
	if !strings.Contains(preCommands[1], managedMarker) {
		t.Fatalf("自有 PreToolUse 命令缺少所有权标记: %q", preCommands[1])
	}
	stopCommands := groupCommands(t, doc, "Stop")
	if len(stopCommands) != 2 || stopCommands[0] != "user-stop-hook" {
		t.Fatalf("Stop 用户条目未保留: %v", stopCommands)
	}
	if got := groupCommands(t, doc, "FutureEvent"); len(got) != 1 || got[0] != "future-hook" {
		t.Fatalf("未知事件未被原样保留: %v", got)
	}
	for _, event := range managedEvents {
		if handlers := managedFor(t, doc, event); len(handlers) != 1 {
			t.Fatalf("%s 自有 handler 数 = %d，期望 1", event, len(handlers))
		}
	}
}

func TestInstallHooksIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	writeHooksFile(t, path, userHooksJSON)

	timeouts := HookTimeouts{Normal: 10, Short: 3}
	if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", timeouts); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	firstBackups, _ := filepath.Glob(path + ".axivow.*.bak")
	if len(firstBackups) != 0 {
		t.Fatalf("安装后不应残留自有备份: %v", firstBackups)
	}
	if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", timeouts); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("重复安装改写了文件")
	}
	backups, _ := filepath.Glob(path + ".axivow.*.bak")
	if len(backups) != 0 {
		t.Fatalf("重复安装不应残留备份: %v", backups)
	}
	if _, err := os.Stat(path + ".axivow.lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("锁文件未释放: %v", err)
	}
}

func TestInstallHooksUpgradesInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	writeHooksFile(t, path, userHooksJSON)

	if err := InstallHooks(path, "/opt/old/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	before := readDoc(t, path)
	index := -1
	for i, rawGroup := range before.hooks["PreToolUse"] {
		group, err := parseGroup(rawGroup)
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range group.handlers {
			if isManagedHandler(raw) {
				index = i
			}
		}
	}
	if index < 0 {
		t.Fatal("首次安装后未找到自有条目")
	}

	if err := InstallHooks(path, "/opt/new/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	doc := readDoc(t, path)
	handlers := managedFor(t, doc, "PreToolUse")
	if len(handlers) != 1 {
		t.Fatalf("升级后 PreToolUse 自有 handler 数 = %d，期望 1", len(handlers))
	}
	if !strings.Contains(handlers[0].Command, "/opt/new/axivow-agent") {
		t.Fatalf("升级后命令未替换: %q", handlers[0].Command)
	}
	if strings.Contains(handlers[0].Command, "/opt/old/axivow-agent") {
		t.Fatalf("升级后仍残留旧命令: %q", handlers[0].Command)
	}
	upgradedIndex := -1
	for i, rawGroup := range doc.hooks["PreToolUse"] {
		group, err := parseGroup(rawGroup)
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range group.handlers {
			if isManagedHandler(raw) {
				upgradedIndex = i
			}
		}
	}
	if upgradedIndex != index {
		t.Fatalf("升级未在原位置替换：旧位置 %d，新位置 %d", index, upgradedIndex)
	}
	backups, _ := filepath.Glob(path + ".axivow.*.bak")
	if len(backups) != 0 {
		t.Fatalf("升级后不应残留自有备份: %v", backups)
	}
}

func TestUninstallHooksRemovesOnlyOwnedEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	writeHooksFile(t, path, userHooksJSON)
	if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	// 模拟历史安装遗留的备份；卸载必须清理。
	staleBackup := path + ".axivow.20260101T000000.000000000.bak"
	writeHooksFile(t, staleBackup, `{"hooks":{}}`)

	if err := UninstallHooks(path); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	backups, _ := filepath.Glob(path + ".axivow.*.bak")
	if len(backups) != 0 {
		t.Fatalf("卸载后不应残留自有备份: %v", backups)
	}
	doc := readDoc(t, path)
	if got := strings.TrimSpace(string(doc.top["description"])); got != `"用户自己的 hooks"` {
		t.Fatalf("description 被删除: %s", got)
	}
	if got := groupCommands(t, doc, "PreToolUse"); len(got) != 1 || got[0] != "/usr/local/bin/user-hook" {
		t.Fatalf("用户 PreToolUse 条目未保留: %v", got)
	}
	if got := groupCommands(t, doc, "Stop"); len(got) != 1 || got[0] != "user-stop-hook" {
		t.Fatalf("用户 Stop 条目未保留: %v", got)
	}
	if got := groupCommands(t, doc, "FutureEvent"); len(got) != 1 || got[0] != "future-hook" {
		t.Fatalf("未知事件未保留: %v", got)
	}
	for _, event := range managedEvents {
		if event == "PreToolUse" || event == "Stop" {
			continue
		}
		if _, ok := doc.hooks[event]; ok {
			t.Fatalf("卸载后仍保留事件 %q", event)
		}
		if handlers := managedFor(t, doc, event); len(handlers) != 0 {
			t.Fatalf("卸载后 %s 仍有自有 handler", event)
		}
	}
	if _, ok := doc.top["hooks"]; !ok {
		t.Fatal("卸载不应删除 hooks 字段")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("卸载不应删除整个 hooks.json: %v", err)
	}
}

func TestUninstallHooksMissingFileIsNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := UninstallHooks(path); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("文件不存在时不应创建 hooks.json: %v", err)
	}
}

func TestInstallHooksRejectsCorruptJSONWithoutOverwrite(t *testing.T) {
	for name, body := range map[string]string{
		"截断":  `{"hooks": {`,
		"数组":  `[]`,
		"非对象": `"hooks"`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hooks.json")
			writeHooksFile(t, path, body)
			if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err == nil {
				t.Fatal("损坏的 JSON 应返回错误")
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != body {
				t.Fatalf("损坏文件被改写: %q", after)
			}
		})
	}
}

func TestInstallHooksShortTimeoutForSessionEndAndInterrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{Normal: 7, Short: 2}); err != nil {
		t.Fatal(err)
	}
	doc := readDoc(t, path)
	for _, event := range []string{"SessionEnd", "Interrupt"} {
		handlers := managedFor(t, doc, event)
		if len(handlers) != 1 || handlers[0].Timeout != 2 {
			t.Fatalf("%s timeout = %+v，期望 2", event, handlers)
		}
	}
	for _, event := range []string{"PreToolUse", "Stop", "UserPromptSubmit"} {
		handlers := managedFor(t, doc, event)
		if len(handlers) != 1 || handlers[0].Timeout != 7 {
			t.Fatalf("%s timeout = %+v，期望 7", event, handlers)
		}
	}
}

func TestInstallHooksValidatesTimeoutRange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	cases := []HookTimeouts{
		{Normal: 121},
		{Normal: -1},
		{Short: 4},
		{Short: -1},
	}
	for _, timeouts := range cases {
		if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", timeouts); err == nil {
			t.Fatalf("超范围超时 %+v 应被拒绝", timeouts)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("校验失败时不应创建 hooks.json: %v", err)
	}
}

func TestInstallHooksCommandShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	exe := "/opt/Axivow Agent/axivow-agent"
	config := "/etc/axivow/agent.yaml"
	if err := InstallHooks(path, exe, config, HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	handlers := managedFor(t, readDoc(t, path), "PreToolUse")
	if len(handlers) != 1 {
		t.Fatalf("PreToolUse handler 数 = %d", len(handlers))
	}
	want := "'/opt/Axivow Agent/axivow-agent' hook --config '/etc/axivow/agent.yaml' --agent codex --event PreToolUse --managed-by axivow"
	if handlers[0].Command != want {
		t.Fatalf("Unix 命令 = %q，期望 %q", handlers[0].Command, want)
	}
	if handlers[0].CommandWindows != `"/opt/Axivow Agent/axivow-agent" hook --config "/etc/axivow/agent.yaml" --agent codex --event PreToolUse --managed-by axivow` {
		t.Fatalf("Windows 命令 = %q", handlers[0].CommandWindows)
	}
}

func TestVerifyHooksStates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if got, err := VerifyHooks(path, "whatever"); err != nil || got != "missing" {
		t.Fatalf("文件缺失时 = %q/%v，期望 missing", got, err)
	}

	hash := ExpectedHooksHash("/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{})
	if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	if got, err := VerifyHooks(path, hash); err != nil || got != "ok" {
		t.Fatalf("安装后 = %q/%v，期望 ok", got, err)
	}
	if got, err := VerifyHooks(path, "stale-hash"); err != nil || got != "modified" {
		t.Fatalf("hash 不匹配时 = %q/%v，期望 modified", got, err)
	}

	foreign := filepath.Join(t.TempDir(), "hooks.json")
	writeHooksFile(t, foreign, userHooksJSON)
	if got, err := VerifyHooks(foreign, hash); err != nil || got != "foreign" {
		t.Fatalf("无自有条目时 = %q/%v，期望 foreign", got, err)
	}

	corrupt := filepath.Join(t.TempDir(), "hooks.json")
	writeHooksFile(t, corrupt, `{"hooks": {`)
	if _, err := VerifyHooks(corrupt, hash); err == nil {
		t.Fatal("损坏的 hooks.json 应返回错误，而不是四态之一")
	}
}

func TestVerifyHooksDetectsTamperedCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	hash := ExpectedHooksHash("/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{})
	if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(data), "hook --config", "hook --tampered --config", 1)
	writeHooksFile(t, path, tampered)
	if got, err := VerifyHooks(path, hash); err != nil || got != "modified" {
		t.Fatalf("命令被篡改时 = %q/%v，期望 modified", got, err)
	}
}

func TestHooksPathUsesCodexHome(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(home, ".codex", "hooks.json")
	if got := HooksPath(home); got != want {
		t.Fatalf("HooksPath = %q，期望 %q", got, want)
	}
}

// 14 个官方事件用独立期望列表断言，避免用 managedEvents 自证。
func TestInstallHooksCoversOfficialEventCatalog(t *testing.T) {
	want := []string{
		"SessionStart", "SessionEnd", "SubagentStart", "SubagentStop",
		"PreToolUse", "PermissionRequest", "PostToolUse", "PreCompact",
		"PostCompact", "UserPromptSubmit", "Stop", "Interrupt", "PreModelRequest", "PostModelRequest",
	}
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	doc := readDoc(t, path)
	if len(doc.hooks) != len(want) {
		t.Fatalf("安装事件数 = %d，期望 %d: %v", len(doc.hooks), len(want), doc.hooks)
	}
	for _, event := range want {
		handlers := managedFor(t, doc, event)
		if len(handlers) != 1 {
			t.Fatalf("%s 自有 handler 数 = %d，期望 1", event, len(handlers))
		}
		if handlers[0].Command != "'/opt/axivow/axivow-agent' hook --config '/etc/axivow/agent.yaml' --agent codex --event "+event+" "+managedMarker {
			t.Fatalf("%s 命令 = %q", event, handlers[0].Command)
		}
	}
}

func TestOwnershipMarkerRequiresExactToken(t *testing.T) {
	cases := []struct {
		command string
		want    bool
	}{
		{"'/opt/axivow-agent' hook --agent codex --event PreToolUse --managed-by axivow", true},
		{"'/opt/axivow-agent' hook --managed-by=axivow", true},
		{"'/opt/axivow-agent' hook --managed-by axivow-custom", false},
		{"'/opt/axivow-agent' hook --managed-by axivow2", false},
		{"x--managed-by axivow", false},
		{"'/opt/axivow-agent' hook", false},
	}
	for _, tc := range cases {
		raw, err := json.Marshal(map[string]string{"type": "command", "command": tc.command})
		if err != nil {
			t.Fatal(err)
		}
		if got := isManagedHandler(raw); got != tc.want {
			t.Fatalf("isManagedHandler(%q) = %v，期望 %v", tc.command, got, tc.want)
		}
	}
}

func TestUninstallHooksKeepsForeignMarkerLikeCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	writeHooksFile(t, path, `{
  "hooks": {
    "PreToolUse": [
      {"hooks": [{"type": "command", "command": "/usr/local/bin/other --managed-by axivow-custom"}]}
    ]
  }
}
`)
	if err := InstallHooks(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	if err := UninstallHooks(path); err != nil {
		t.Fatal(err)
	}
	if got := groupCommands(t, readDoc(t, path), "PreToolUse"); len(got) != 1 || got[0] != "/usr/local/bin/other --managed-by axivow-custom" {
		t.Fatalf("非精确 token 的用户条目被误删: %v", got)
	}
}

func TestVerifyHooksEmptyFileIsMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	writeHooksFile(t, path, "  \n")
	if got, err := VerifyHooks(path, "hash"); err != nil || got != "missing" {
		t.Fatalf("空文件 = %q/%v，期望 missing", got, err)
	}
}
