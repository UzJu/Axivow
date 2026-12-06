//go:build !windows

package codex

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter/hookcmd"
)

// systemTestOptions 构造完全隔离在临时目录的系统 hooks 选项；不读取/写入真实
// /etc/codex 或 /var/lib/axivow。
func systemTestOptions(t *testing.T) SystemHooksOptions {
	t.Helper()
	installDir := t.TempDir()
	exePath := filepath.Join(installDir, "axivow-agent")
	if err := os.WriteFile(exePath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	codexDir := filepath.Join(t.TempDir(), "codex")
	return SystemHooksOptions{
		HooksPath:   filepath.Join(codexDir, "hooks.json"),
		WrapperPath: filepath.Join(installDir, systemWrapperName),
		StatePath:   filepath.Join(t.TempDir(), "state", "codex-system-integration.json"),
		ExePath:     exePath,
		Timeouts:    HookTimeouts{Normal: 10, Short: 3},
	}
}

func readHooksMap(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s: %v", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}
	return doc
}

func hooksEvents(t *testing.T, doc map[string]any) map[string][]any {
	t.Helper()
	raw, ok := doc["hooks"].(map[string]any)
	if !ok {
		t.Fatalf("hooks 字段形状异常: %#v", doc["hooks"])
	}
	out := make(map[string][]any, len(raw))
	for event, groups := range raw {
		list, ok := groups.([]any)
		if !ok {
			t.Fatalf("%s 组形状异常", event)
		}
		out[event] = list
	}
	return out
}

func commandsForEvent(t *testing.T, groups []any) []string {
	t.Helper()
	var out []string
	for _, rawGroup := range groups {
		group, ok := rawGroup.(map[string]any)
		if !ok {
			t.Fatalf("组不是对象: %#v", rawGroup)
		}
		handlers, _ := group["hooks"].([]any)
		for _, rawHandler := range handlers {
			handler, ok := rawHandler.(map[string]any)
			if !ok {
				t.Fatalf("handler 不是对象: %#v", rawHandler)
			}
			if command, ok := handler["command"].(string); ok {
				out = append(out, command)
			}
		}
	}
	return out
}

func TestInstallSystemHooksWritesManagedEvents(t *testing.T) {
	opts := systemTestOptions(t)
	state, err := InstallSystemHooks(opts)
	if err != nil {
		t.Fatalf("InstallSystemHooks: %v", err)
	}
	if state.Scope != ScopeSystem {
		t.Fatalf("state.Scope = %q，期望 system", state.Scope)
	}
	if state.HooksHash == "" || state.WrapperPath != opts.WrapperPath {
		t.Fatalf("状态缺少指纹或包装器路径: %+v", state)
	}
	info, err := os.Stat(opts.WrapperPath)
	if err != nil {
		t.Fatalf("包装器未安装: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("包装器权限 = %o，期望 0755", info.Mode().Perm())
	}
	data, err := os.ReadFile(opts.WrapperPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, want := range []string{
		"#!/bin/sh",
		`home=${HOME-}`,
		`[ -f "$config" ] || axivow_consume_stdin`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("包装器缺少 %q:\n%s", want, script)
		}
	}
	if !strings.Contains(script, "exec "+hookcmd.ShellQuote(opts.ExePath)) {
		t.Fatalf("包装器未使用绝对 Agent 路径:\n%s", script)
	}

	doc := readHooksMap(t, opts.HooksPath)
	events := hooksEvents(t, doc)
	if len(events) != len(managedEvents) {
		t.Fatalf("安装事件数 = %d，期望 %d", len(events), len(managedEvents))
	}
	for _, event := range managedEvents {
		commands := commandsForEvent(t, events[event])
		if len(commands) != 1 {
			t.Fatalf("%s 有 %d 个 handler，期望 1", event, len(commands))
		}
		want := hookcmd.ShellQuote(opts.WrapperPath) + " " + event + " " + managedMarker
		if commands[0] != want {
			t.Fatalf("%s command = %q，期望 %q", event, commands[0], want)
		}
	}
	raw, _ := os.ReadFile(opts.HooksPath)
	if strings.Contains(string(raw), "commandWindows") {
		t.Fatalf("系统 hooks.json 不得包含 commandWindows:\n%s", raw)
	}
	stateInfo, err := os.Stat(opts.StatePath)
	if err != nil {
		t.Fatalf("状态文件未写入: %v", err)
	}
	if stateInfo.Mode().Perm() != 0o600 {
		t.Fatalf("状态文件权限 = %o，期望 0600", stateInfo.Mode().Perm())
	}
	if loaded, err := ReadSystemIntegrationState(opts.StatePath); err != nil || loaded.HooksHash != state.HooksHash {
		t.Fatalf("状态文件回读失败: %+v %v", loaded, err)
	}
}

func shellQuoteForTest(path string) string { return hookcmd.ShellQuote(path) }

func TestInstallSystemHooksIdempotent(t *testing.T) {
	opts := systemTestOptions(t)
	if _, err := InstallSystemHooks(opts); err != nil {
		t.Fatalf("首次安装: %v", err)
	}
	first, err := os.ReadFile(opts.HooksPath)
	if err != nil {
		t.Fatal(err)
	}
	wrapperFirst, err := os.ReadFile(opts.WrapperPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSystemHooks(opts); err != nil {
		t.Fatalf("重复安装: %v", err)
	}
	second, err := os.ReadFile(opts.HooksPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatalf("幂等安装重写了 hooks.json:\n--- first\n%s\n--- second\n%s", first, second)
	}
	wrapperSecond, err := os.ReadFile(opts.WrapperPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(wrapperFirst) != string(wrapperSecond) {
		t.Fatal("幂等安装重写了包装器")
	}
}

func TestInstallSystemHooksPreservesAdminEntries(t *testing.T) {
	opts := systemTestOptions(t)
	if err := os.MkdirAll(filepath.Dir(opts.HooksPath), 0o755); err != nil {
		t.Fatal(err)
	}
	admin := `{
  "description": "admin hooks",
  "custom": {"keep": true},
  "hooks": {
    "PreToolUse": [{"matcher": "^Bash$", "hooks": [{"type": "command", "command": "echo admin", "timeout": 5}]}],
    "Stop": [{"hooks": [{"type": "command", "command": "echo stop", "timeout": 2}]}]
  }
}`
	if err := os.WriteFile(opts.HooksPath, []byte(admin), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSystemHooks(opts); err != nil {
		t.Fatalf("InstallSystemHooks: %v", err)
	}
	doc := readHooksMap(t, opts.HooksPath)
	if doc["description"] != "admin hooks" {
		t.Fatalf("description 被改写: %#v", doc["description"])
	}
	if _, ok := doc["custom"]; !ok {
		t.Fatal("未知顶层字段被删除")
	}
	events := hooksEvents(t, doc)
	pre := strings.Join(commandsForEvent(t, events["PreToolUse"]), "\n")
	if !strings.Contains(pre, "echo admin") {
		t.Fatalf("管理员 PreToolUse 条目被删除: %s", pre)
	}
	stop := strings.Join(commandsForEvent(t, events["Stop"]), "\n")
	if !strings.Contains(stop, "echo stop") {
		t.Fatalf("管理员 Stop 条目被删除: %s", stop)
	}

	if err := UninstallSystemHooks(opts); err != nil {
		t.Fatalf("UninstallSystemHooks: %v", err)
	}
	doc = readHooksMap(t, opts.HooksPath)
	if doc["description"] != "admin hooks" {
		t.Fatal("卸载改写了 description")
	}
	events = hooksEvents(t, doc)
	for event, groups := range events {
		for _, command := range commandsForEvent(t, groups) {
			if strings.Contains(command, managedMarker) {
				t.Fatalf("卸载后仍残留自有 handler: %s %s", event, command)
			}
		}
	}
	if _, err := os.Stat(opts.WrapperPath); !os.IsNotExist(err) {
		t.Fatalf("包装器未删除: %v", err)
	}
	if _, err := os.Stat(opts.StatePath); !os.IsNotExist(err) {
		t.Fatalf("状态文件未删除: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(opts.HooksPath)); err != nil {
		t.Fatalf("卸载不应删除 /etc/codex 等价目录: %v", err)
	}
}

func TestInstallSystemHooksCreatesAndRemovesOwnedFile(t *testing.T) {
	opts := systemTestOptions(t)
	if _, err := InstallSystemHooks(opts); err != nil {
		t.Fatalf("InstallSystemHooks: %v", err)
	}
	if err := UninstallSystemHooks(opts); err != nil {
		t.Fatalf("UninstallSystemHooks: %v", err)
	}
	if _, err := os.Stat(opts.HooksPath); !os.IsNotExist(err) {
		t.Fatalf("Axivow 创建且只剩空 hooks 的文件应被删除: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(opts.HooksPath)); err != nil {
		t.Fatalf("卸载不应删除目录: %v", err)
	}
}

func TestInstallSystemHooksRejectsSymlinks(t *testing.T) {
	opts := systemTestOptions(t)
	if err := os.MkdirAll(filepath.Dir(opts.HooksPath), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target.json")
	if err := os.WriteFile(target, []byte(`{"hooks":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, opts.HooksPath); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSystemHooks(opts); err == nil {
		t.Fatal("符号链接 hooks.json 必须被拒绝")
	}
	info, err := os.Lstat(opts.HooksPath)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("拒绝安装后符号链接不应被替换: %v", err)
	}
}

func TestInstallSystemHooksRejectsSymlinkedDirectory(t *testing.T) {
	opts := systemTestOptions(t)
	dir := filepath.Dir(opts.HooksPath)
	target := t.TempDir()
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSystemHooks(opts); err == nil {
		t.Fatal("符号链接 /etc/codex 等价目录必须被拒绝")
	} else if !strings.Contains(err.Error(), dir) {
		t.Fatalf("错误应包含路径 %s: %v", dir, err)
	}
}

func TestInstallSystemHooksRejectsWritableDirectory(t *testing.T) {
	opts := systemTestOptions(t)
	dir := filepath.Dir(opts.HooksPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	opts.EnforceOwnership = true
	if _, err := InstallSystemHooks(opts); err == nil {
		t.Fatal("组/其他可写目录必须被拒绝")
	} else if !strings.Contains(err.Error(), dir) {
		t.Fatalf("错误应包含路径 %s: %v", dir, err)
	}
}

func TestInstallSystemHooksRejectsCorruptJSON(t *testing.T) {
	opts := systemTestOptions(t)
	if err := os.MkdirAll(filepath.Dir(opts.HooksPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("{not json")
	if err := os.WriteFile(opts.HooksPath, original, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSystemHooks(opts); err == nil {
		t.Fatal("损坏的 hooks.json 必须拒绝写入")
	}
	got, err := os.ReadFile(opts.HooksPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(original) {
		t.Fatalf("拒绝写入后原文件被修改: %s", got)
	}
}

func TestSystemWrapperFailOpen(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh 不可用")
	}
	opts := systemTestOptions(t)
	logPath := filepath.Join(t.TempDir(), "args.log")
	agent := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + shellQuoteForTest(logPath) + "\nexit 0\n"
	if err := os.WriteFile(opts.ExePath, []byte(agent), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSystemHooks(opts); err != nil {
		t.Fatalf("InstallSystemHooks: %v", err)
	}
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".axivow"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".axivow", "agent.yaml"), []byte("backend: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runWrapper := func(env []string, event string) {
		t.Helper()
		cmd := exec.Command("sh", opts.WrapperPath, event, "--managed-by", "axivow")
		cmd.Env = env
		cmd.Stdin = strings.NewReader(`{"hook_event_name":"PreToolUse"}`)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("包装器退出非 0（%s）：%v\n%s", event, err, out)
		}
	}

	runWrapper([]string{"HOME=" + home}, "PreToolUse")
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("有效事件未调用 Agent: %v", err)
	}
	want := "hook --config " + filepath.Join(home, ".axivow", "agent.yaml") + " --agent codex --event PreToolUse --managed-by axivow"
	if !strings.Contains(string(logged), want) {
		t.Fatalf("Agent 参数 = %q，期望包含 %q", logged, want)
	}

	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	runWrapper([]string{"HOME=" + home}, "BogusEvent")
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatal("未知事件不得调用 Agent")
	}

	runWrapper([]string{"HOME=" + t.TempDir()}, "PreToolUse")
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatal("缺少用户配置时不得调用 Agent")
	}

	runWrapper([]string{"PATH=" + os.Getenv("PATH")}, "PreToolUse")
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatal("HOME 缺失时不得调用 Agent")
	}
}
