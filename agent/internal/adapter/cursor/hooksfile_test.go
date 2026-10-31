package cursor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
)

const (
	testExe    = "/opt/axivow/bin/axivow-agent"
	testConfig = "/etc/axivow/agent.yaml"
)

func hooksTestOptions() HookOptions {
	return HookOptions{TimeoutSeconds: 10, FailClosed: false, Scope: HookScopeProject}
}

func writeHooksJSON(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("写入 hooks.json 失败: %v", err)
	}
}

func readHooksJSON(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 hooks.json 失败: %v", err)
	}
	return data
}

// decodeHooksDocument 解析 hooks.json 的顶层对象与 hooks 映射，测试用于断言
// 原始字段是否被原样保留。
func decodeHooksDocument(t *testing.T, path string) (map[string]json.RawMessage, map[string][]json.RawMessage) {
	t.Helper()
	data := bytes.TrimPrefix(readHooksJSON(t, path), utf8BOM)
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatalf("hooks.json 不是合法 JSON: %v (%s)", err, data)
	}
	hooks := map[string][]json.RawMessage{}
	if raw, ok := root["hooks"]; ok {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			t.Fatalf("hooks 字段不是对象: %v", err)
		}
	}
	return root, hooks
}

func decodeHookEntry(t *testing.T, raw json.RawMessage) (hookEntry, map[string]json.RawMessage) {
	t.Helper()
	var entry hookEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatalf("条目不是预期结构: %v (%s)", err, raw)
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("条目不是 JSON 对象: %v", err)
	}
	return entry, fields
}

func ownedHookEntries(t *testing.T, hooks map[string][]json.RawMessage, event string) []hookEntry {
	t.Helper()
	var owned []hookEntry
	for _, raw := range hooks[event] {
		entry, _ := decodeHookEntry(t, raw)
		if isAxivowHookEntry(entry) {
			owned = append(owned, entry)
		}
	}
	return owned
}

func hooksBackupCount(t *testing.T, path string) int {
	t.Helper()
	matches, err := filepath.Glob(path + ".axivow.*.bak")
	if err != nil {
		t.Fatalf("Glob: %v", err)
	}
	return len(matches)
}

// compactJSON 规范化 whitespace，用于比较保留条目时不把缩进差异当作改写。
func compactJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		t.Fatalf("压缩 JSON 失败: %v (%s)", err, raw)
	}
	return out.String()
}

func assertJSONEqual(t *testing.T, raw []byte, want string) {
	t.Helper()
	if got := compactJSON(t, raw); got != compactJSON(t, []byte(want)) {
		t.Fatalf("JSON 内容被改写: %s，期望 %s", got, want)
	}
}

func TestHooksFileInstallCreatesVersionedEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	if err := InstallHooks(path, testExe, testConfig, hooksTestOptions()); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	root, hooks := decodeHooksDocument(t, path)
	if got := string(root["version"]); got != "1" {
		t.Fatalf("version = %s，期望 1", got)
	}
	events := ManagedEvents()
	if len(hooks) != len(events) {
		t.Fatalf("hooks 事件数 = %d，期望 %d", len(hooks), len(events))
	}
	for _, event := range events {
		entries := hooks[event]
		if len(entries) != 1 {
			t.Fatalf("%s 条目数 = %d，期望 1", event, len(entries))
		}
		entry, fields := decodeHookEntry(t, entries[0])
		if len(fields) != 3 {
			t.Fatalf("%s 条目字段 = %v，只允许 command/timeout/failClosed", event, fields)
		}
		for _, key := range []string{"command", "timeout", "failClosed"} {
			if _, ok := fields[key]; !ok {
				t.Fatalf("%s 条目缺少字段 %q", event, key)
			}
		}
		if _, ok := fields["matcher"]; ok {
			t.Fatalf("%s 条目不得写 matcher", event)
		}
		if entry.Timeout != 10 || entry.FailClosed {
			t.Fatalf("%s 条目 = %+v", event, entry)
		}
		if !strings.Contains(entry.Command, "--managed-by axivow") {
			t.Fatalf("%s 命令缺少所有权标记: %q", event, entry.Command)
		}
		if !strings.Contains(entry.Command, "--agent cursor --event "+event) {
			t.Fatalf("%s 命令事件不匹配: %q", event, entry.Command)
		}
		if !strings.Contains(entry.Command, testExe) || !strings.Contains(entry.Command, testConfig) {
			t.Fatalf("%s 命令未使用绝对路径: %q", event, entry.Command)
		}
	}
}

func TestHooksFileInstallPreservesUserContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	writeHooksJSON(t, path, `{
  "version": 1,
  "custom_top": {"keep": true},
  "hooks": {
    "preToolUse": [
      {"command": "user-script --check", "extra": {"nested": 1}},
      {"command": "team-script"}
    ],
    "customEvent": [{"command": "other-script"}]
  }
}`)
	if err := InstallHooks(path, testExe, testConfig, hooksTestOptions()); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	root, hooks := decodeHooksDocument(t, path)
	assertJSONEqual(t, root["custom_top"], `{"keep": true}`)
	pre := hooks["preToolUse"]
	if len(pre) != 3 {
		t.Fatalf("preToolUse 条目数 = %d，期望保留 2 个用户条目 + 1 个自有条目", len(pre))
	}
	assertJSONEqual(t, pre[0], `{"command": "user-script --check", "extra": {"nested": 1}}`)
	assertJSONEqual(t, pre[1], `{"command": "team-script"}`)
	if owned := ownedHookEntries(t, hooks, "preToolUse"); len(owned) != 1 {
		t.Fatalf("自有条目数 = %d", len(owned))
	}
	assertJSONEqual(t, hooks["customEvent"][0], `{"command": "other-script"}`)
}

func TestHooksFileInstallIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	if err := InstallHooks(path, testExe, testConfig, hooksTestOptions()); err != nil {
		t.Fatalf("首次 InstallHooks: %v", err)
	}
	first := readHooksJSON(t, path)
	backups := hooksBackupCount(t, path)
	if err := InstallHooks(path, testExe, testConfig, hooksTestOptions()); err != nil {
		t.Fatalf("重复 InstallHooks: %v", err)
	}
	if second := readHooksJSON(t, path); !bytes.Equal(first, second) {
		t.Fatal("重复安装改写了文件内容")
	}
	if got := hooksBackupCount(t, path); got != backups {
		t.Fatalf("重复安装新增备份 %d -> %d", backups, got)
	}
	_, hooks := decodeHooksDocument(t, path)
	for _, event := range ManagedEvents() {
		if entries := ownedHookEntries(t, hooks, event); len(entries) != 1 {
			t.Fatalf("%s 重复安装后自有条目数 = %d", event, len(entries))
		}
	}
}

func TestHooksFileInstallUpgradesInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	if err := InstallHooks(path, "/opt/old/axivow-agent", testConfig, hooksTestOptions()); err != nil {
		t.Fatalf("旧版本 InstallHooks: %v", err)
	}
	opts := hooksTestOptions()
	opts.TimeoutSeconds = 30
	opts.FailClosed = true
	if err := InstallHooks(path, "/opt/new/axivow-agent", "/etc/axivow/new.yaml", opts); err != nil {
		t.Fatalf("升级 InstallHooks: %v", err)
	}
	_, hooks := decodeHooksDocument(t, path)
	for _, event := range ManagedEvents() {
		entries := ownedHookEntries(t, hooks, event)
		if len(entries) != 1 {
			t.Fatalf("%s 升级后自有条目数 = %d", event, len(entries))
		}
		if strings.Contains(entries[0].Command, "/opt/old/") {
			t.Fatalf("%s 命令未原地升级: %q", event, entries[0].Command)
		}
		if !strings.Contains(entries[0].Command, "/opt/new/axivow-agent") ||
			!strings.Contains(entries[0].Command, "/etc/axivow/new.yaml") {
			t.Fatalf("%s 命令路径未更新: %q", event, entries[0].Command)
		}
		if entries[0].Timeout != 30 || !entries[0].FailClosed {
			t.Fatalf("%s 条目未更新: %+v", event, entries[0])
		}
	}
}

func TestHooksFileUninstallRemovesOnlyOwnedEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	writeHooksJSON(t, path, `{
  "version": 1,
  "hooks": {
    "preToolUse": [{"command": "user-script"}],
    "customEvent": [{"command": "other-script"}]
  }
}`)
	if err := InstallHooks(path, testExe, testConfig, hooksTestOptions()); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	if err := UninstallHooks(path); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	root, hooks := decodeHooksDocument(t, path)
	if got := string(root["version"]); got != "1" {
		t.Fatal("卸载必须保留 version")
	}
	assertJSONEqual(t, hooks["preToolUse"][0], `{"command": "user-script"}`)
	if len(hooks["preToolUse"]) != 1 {
		t.Fatalf("preToolUse 剩余条目 = %v", hooks["preToolUse"])
	}
	assertJSONEqual(t, hooks["customEvent"][0], `{"command": "other-script"}`)
	for _, event := range ManagedEvents() {
		if len(ownedHookEntries(t, hooks, event)) != 0 {
			t.Fatalf("%s 仍残留 Axivow 条目", event)
		}
	}
}

func TestHooksFileUninstallDeletesAxivowCreatedFileAndDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".cursor")
	path := filepath.Join(dir, "hooks.json")
	created, err := InstallHooksRecording(path, testExe, testConfig, hooksTestOptions())
	if err != nil {
		t.Fatalf("InstallHooksRecording: %v", err)
	}
	if len(created) != 2 {
		t.Fatalf("新建安装应记录 hooks.json 与 .cursor 目录，实际 %v", created)
	}
	if err := UninstallHooks(path, created...); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("Axivow 新建的 hooks.json 应被删除，stat err = %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("空 .cursor 目录应被删除，stat err = %v", err)
	}
}

// TestHooksFileUninstallKeepsPreexistingVersionOnlyFile：用户预存的仅 version
// 文件在卸载后必须保留，即使它不再包含任何自有条目。
func TestHooksFileUninstallKeepsPreexistingVersionOnlyFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".cursor")
	path := filepath.Join(dir, "hooks.json")
	writeHooksJSON(t, path, `{"version":1}`)
	created, err := InstallHooksRecording(path, testExe, testConfig, hooksTestOptions())
	if err != nil {
		t.Fatalf("InstallHooksRecording: %v", err)
	}
	if len(created) != 0 {
		t.Fatalf("文件与目录已存在时不得记录为创建，实际 %v", created)
	}
	if err := UninstallHooks(path, created...); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	root, hooks := decodeHooksDocument(t, path)
	if got := string(root["version"]); got != "1" {
		t.Fatalf("用户预存的仅 version 文件被删除或改写: version=%s", got)
	}
	if len(hooks) != 0 {
		t.Fatalf("卸载后不应残留 hooks 条目: %v", hooks)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("用户目录不应被删除: %v", err)
	}
}

func TestHooksFileUninstallKeepsUserFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".cursor")
	path := filepath.Join(dir, "hooks.json")
	body := `{"version":1,"hooks":{"preToolUse":[{"command":"user-script"}]}}`
	writeHooksJSON(t, path, body)
	if err := UninstallHooks(path); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	if got := readHooksJSON(t, path); string(got) != body {
		t.Fatalf("用户文件被改写: %s", got)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("用户目录不应被删除: %v", err)
	}
}

func TestHooksFileRejectsCorruptJSONWithoutOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	writeHooksJSON(t, path, `{ not json`)
	before := readHooksJSON(t, path)
	if err := InstallHooks(path, testExe, testConfig, hooksTestOptions()); err == nil {
		t.Fatal("损坏 JSON 应返回错误")
	}
	if got := readHooksJSON(t, path); !bytes.Equal(before, got) {
		t.Fatal("损坏 JSON 被覆写")
	}
	if err := UninstallHooks(path); err == nil {
		t.Fatal("卸载损坏 JSON 应返回错误")
	}
	if got := readHooksJSON(t, path); !bytes.Equal(before, got) {
		t.Fatal("卸载改写了损坏文件")
	}
}

func TestHooksFileAcceptsUTF8BOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	body := append([]byte{}, utf8BOM...)
	body = append(body, `{"version":1,"hooks":{"preToolUse":[{"command":"user-script"}]}}`...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("写入 BOM 文件: %v", err)
	}
	if err := InstallHooks(path, testExe, testConfig, hooksTestOptions()); err != nil {
		t.Fatalf("带 BOM 的 InstallHooks: %v", err)
	}
	_, hooks := decodeHooksDocument(t, path)
	assertJSONEqual(t, hooks["preToolUse"][0], `{"command":"user-script"}`)
	if err := UninstallHooks(path); err != nil {
		t.Fatalf("带 BOM 的 UninstallHooks: %v", err)
	}
	_, hooks = decodeHooksDocument(t, path)
	assertJSONEqual(t, hooks["preToolUse"][0], `{"command":"user-script"}`)
}

func TestHooksFileAddsMissingVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	writeHooksJSON(t, path, `{"hooks":{"preToolUse":[{"command":"user-script"}]}}`)
	if err := InstallHooks(path, testExe, testConfig, hooksTestOptions()); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	root, hooks := decodeHooksDocument(t, path)
	if got := string(root["version"]); got != "1" {
		t.Fatalf("缺失 version 应补 1，实际 %s", got)
	}
	assertJSONEqual(t, hooks["preToolUse"][0], `{"command":"user-script"}`)
}

func TestHooksFileRejectsUnknownTopLevelWithoutVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	writeHooksJSON(t, path, `{"hooks":{},"custom":1}`)
	before := readHooksJSON(t, path)
	if err := InstallHooks(path, testExe, testConfig, hooksTestOptions()); err == nil {
		t.Fatal("缺少 version 且含未知顶层字段时应拒绝安装")
	}
	if got := readHooksJSON(t, path); !bytes.Equal(before, got) {
		t.Fatal("被拒绝的文件不应被覆盖")
	}
}

func TestHooksFileRejectsUnsupportedVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	writeHooksJSON(t, path, `{"version":2,"hooks":{}}`)
	before := readHooksJSON(t, path)
	if err := InstallHooks(path, testExe, testConfig, hooksTestOptions()); err == nil {
		t.Fatal("非 1 的 version 应被拒绝")
	}
	if got := readHooksJSON(t, path); !bytes.Equal(before, got) {
		t.Fatal("被拒绝的文件不应被覆盖")
	}
}

func TestHooksFileVerifyStatuses(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	opts := hooksTestOptions()
	if got, err := VerifyHooks(path, ""); err != nil || got != VerifyMissing {
		t.Fatalf("缺失文件状态 = %q, err = %v", got, err)
	}
	if err := InstallHooks(path, testExe, testConfig, opts); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	hash := ExpectedHooksHash(testExe, testConfig, opts)
	if got, err := VerifyHooks(path, hash); err != nil || got != VerifyOK {
		t.Fatalf("完整文件状态 = %q, err = %v", got, err)
	}
	if got, err := VerifyHooks(path, ExpectedHooksHash("/opt/other/axivow-agent", testConfig, opts)); err != nil || got != VerifyModified {
		t.Fatalf("命令不匹配状态 = %q, err = %v", got, err)
	}
	writeHooksJSON(t, path, `{"version":1,"hooks":{"preToolUse":[{"command":"user-script"}]}}`)
	if got, err := VerifyHooks(path, hash); err != nil || got != VerifyForeign {
		t.Fatalf("无自有条目状态 = %q, err = %v", got, err)
	}

	// 同一事件出现多个自有条目：安装器保证恰好一条，重复说明文件被改写。
	dupPath := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	managed, err := json.Marshal(hookEntry{
		Command: hookCommand(testExe, testConfig, "preToolUse"), Timeout: 10, FailClosed: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeHooksJSON(t, dupPath, `{"version":1,"hooks":{"preToolUse":[`+string(managed)+`,`+string(managed)+`]}}`)
	if got, err := VerifyHooks(dupPath, hash); err != nil || got != VerifyModified {
		t.Fatalf("重复自有条目状态 = %q, err = %v，期望 modified", got, err)
	}

	// 文件无法解析或 version 不是 1：无法证明是本安装器写的，归为 foreign。
	corruptPath := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	writeHooksJSON(t, corruptPath, `{ not json`)
	if got, err := VerifyHooks(corruptPath, hash); err != nil || got != VerifyForeign {
		t.Fatalf("损坏文件状态 = %q, err = %v，期望 foreign", got, err)
	}
	versionPath := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	writeHooksJSON(t, versionPath, `{"version":2,"hooks":{"preToolUse":[`+string(managed)+`]}}`)
	if got, err := VerifyHooks(versionPath, hash); err != nil || got != VerifyForeign {
		t.Fatalf("version=2 文件状态 = %q, err = %v，期望 foreign", got, err)
	}
}

func TestHooksFileResolveProjectRoots(t *testing.T) {
	base := t.TempDir()
	rootA := filepath.Join(base, "a")
	rootB := filepath.Join(base, "b")
	for _, dir := range []string{rootA, rootB, filepath.Join(base, "state", ".axivow")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
	}
	file := filepath.Join(base, "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got := ResolveProjectRoots([]string{
		rootA, " " + rootA + " ", rootB, filepath.Join(base, "missing"), file,
		filepath.Join(base, "state", ".axivow"), "",
	})
	want := []string{rootA, rootB}
	if len(got) != len(want) {
		t.Fatalf("ResolveProjectRoots = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ResolveProjectRoots = %v，期望 %v", got, want)
		}
	}
}

func TestHooksFileWindowsCommandUsesPowerShellQuoting(t *testing.T) {
	cmd := hookCommandForGOOS("windows", `C:\Program Files\Axivow\agent.exe`, `C:\ProgramData\Axivow\it's agent.yaml`, "preToolUse")
	if !strings.HasPrefix(cmd, "& 'C:\\Program Files\\Axivow\\agent.exe' hook --config ") {
		t.Fatalf("Windows 命令未使用 PowerShell 语法: %q", cmd)
	}
	if !strings.Contains(cmd, `'C:\ProgramData\Axivow\it''s agent.yaml'`) {
		t.Fatalf("Windows 命令未转义单引号: %q", cmd)
	}
	if !strings.HasSuffix(cmd, "--managed-by axivow") {
		t.Fatalf("Windows 命令缺少所有权标记: %q", cmd)
	}
}

func TestHooksFileUninstallMissingFileIsNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cursor", "hooks.json")
	if err := UninstallHooks(path); err != nil {
		t.Fatalf("UninstallHooks 对不存在文件应返回 nil: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("卸载不得创建文件，stat err = %v", err)
	}
}

func TestVersionAtLeastBoundaries(t *testing.T) {
	cases := []struct {
		version string
		want    bool
	}{
		{"", false},
		{"abc", false},
		{"2.9.9", false},
		{"3.0.0-beta", false},
		{"3.0.0", true},
		{"3.0.1", true},
		{"3.2", true},
		{"3", true},
		{"3.22.12", true},
		{"4.0.0", true},
	}
	for _, tc := range cases {
		if got := VersionAtLeast(tc.version, MinHooksVersion); got != tc.want {
			t.Errorf("VersionAtLeast(%q) = %v，期望 %v", tc.version, got, tc.want)
		}
	}
}

func TestGitTrackedExitCodeMapping(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("假 git 脚本仅用于 Unix 测试环境")
	}
	cases := []struct {
		code int
		want string
	}{
		{0, GitTrackedYes},
		{1, GitTrackedNo},
		{128, GitTrackedUnknown},
		{2, GitTrackedUnknown},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		script := "#!/bin/sh\nexit " + strconv.Itoa(tc.code) + "\n"
		if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
			t.Fatalf("写入假 git: %v", err)
		}
		t.Setenv("PATH", dir)
		if got := runGitTracked(t.TempDir()); got != tc.want {
			t.Errorf("exit %d: GitTracked = %q，期望 %q", tc.code, got, tc.want)
		}
	}
	if got := runGitTracked(""); got != GitTrackedUnknown {
		t.Errorf("空根路径 = %q，期望 unknown", got)
	}
}
