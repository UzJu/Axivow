package cline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	testExe    = "/opt/axivow/axivow-agent"
	testConfig = "/etc/axivow/agent.yaml"
)

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s: %v", path, err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.Split(strings.TrimRight(text, "\n"), "\n")
}

func assertManagedMarker(t *testing.T, path string) {
	t.Helper()
	lines := readLines(t, path)
	if len(lines) < 2 {
		t.Fatalf("%s 行数不足: %v", path, lines)
	}
	if lines[1] != managedHookMarker {
		t.Fatalf("%s 第 2 行 = %q，期望 %q", path, lines[1], managedHookMarker)
	}
}

func newTestHome(t *testing.T) (home, stateDir string) {
	t.Helper()
	home = t.TempDir()
	// Windows 的 Cline 全局 Hook 目录要求 Documents 实际存在；Unix 也保持同一夹具。
	if err := os.MkdirAll(filepath.Join(home, "Documents"), 0o700); err != nil {
		t.Fatalf("创建 Documents: %v", err)
	}
	stateDir = filepath.Join(home, ".axivow")
	return home, stateDir
}

func TestInstallHooksCreatesTheWiredScripts(t *testing.T) {
	home, stateDir := newTestHome(t)
	if err := InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "global", nil); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}

	hooksDir, err := HooksDir(home)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(hooksDir)
	if err != nil {
		t.Fatalf("读取 Hooks 目录: %v", err)
	}
	if len(entries) != 6 {
		t.Fatalf("Hooks 目录应有 6 个脚本，实际 %d", len(entries))
	}

	for _, event := range ManagedHookEvents() {
		path := filepath.Join(hooksDir, hookFileName(event, runtime.GOOS))
		assertManagedMarker(t, path)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "--agent cline --event "+event) {
			t.Fatalf("%s 未调用正确事件: %s", path, data)
		}
		if runtime.GOOS != "windows" {
			if !strings.HasPrefix(string(data), "#!/bin/sh\n") {
				t.Fatalf("%s 缺少 shebang: %q", path, data)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o755 {
				t.Fatalf("%s 权限 = %v，期望 0755", path, info.Mode().Perm())
			}
		}
	}

	manifest, err := ReadManifest(ManifestPath(stateDir))
	if err != nil {
		t.Fatalf("读取 manifest: %v", err)
	}
	if manifest.Schema != "axivow.cline.integration/v1" || manifest.Client != "vscode-extension" {
		t.Fatalf("manifest 标识错误: %+v", manifest)
	}
	if manifest.HooksDir != hooksDir {
		t.Fatalf("manifest.HooksDir = %q，期望 %q", manifest.HooksDir, hooksDir)
	}
	if len(manifest.Entries) != 6 {
		t.Fatalf("manifest 条目 = %d", len(manifest.Entries))
	}
	if manifest.HooksEnabledBefore != true {
		t.Fatalf("缺少 globalState.json 时 hooks_enabled_before 应为 true，得到 %v", manifest.HooksEnabledBefore)
	}
	if manifest.HooksEnabledChanged {
		t.Fatal("默认不应修改 hooksEnabled")
	}
	for _, entry := range manifest.Entries {
		data, err := os.ReadFile(entry.Path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != entry.SHA256 {
			t.Fatalf("%s 的 manifest 哈希不匹配", entry.Path)
		}
		if entry.Mode != "0755" && runtime.GOOS != "windows" {
			t.Fatalf("%s mode = %q，期望 0755", entry.Path, entry.Mode)
		}
	}

	info, err := os.Stat(ManifestPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Fatalf("manifest 权限 = %v，期望 0600", info.Mode().Perm())
	}
}

func TestInstallHooksIsIdempotent(t *testing.T) {
	home, stateDir := newTestHome(t)
	if err := InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "global", nil); err != nil {
		t.Fatal(err)
	}
	hooksDir, _ := HooksDir(home)
	first, err := os.ReadFile(filepath.Join(hooksDir, hookFileName("PreToolUse", runtime.GOOS)))
	if err != nil {
		t.Fatal(err)
	}
	firstManifest, err := os.ReadFile(ManifestPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}

	if err := InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "global", nil); err != nil {
		t.Fatalf("重复安装: %v", err)
	}
	second, err := os.ReadFile(filepath.Join(hooksDir, hookFileName("PreToolUse", runtime.GOOS)))
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("重复安装不应改变脚本内容")
	}
	secondManifest, err := os.ReadFile(ManifestPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	var a, b Manifest
	if err := json.Unmarshal(firstManifest, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(secondManifest, &b); err != nil {
		t.Fatal(err)
	}
	if len(a.Entries) != len(b.Entries) {
		t.Fatalf("重复安装后条目数变化: %d -> %d", len(a.Entries), len(b.Entries))
	}
}

func TestInstallHooksRefusesForeignFile(t *testing.T) {
	home, stateDir := newTestHome(t)
	hooksDir, err := HooksDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(hooksDir, hookFileName("PreToolUse", runtime.GOOS))
	const foreignContent = "#!/bin/sh\necho user-hook\n"
	if err := os.WriteFile(foreign, []byte(foreignContent), 0o755); err != nil {
		t.Fatal(err)
	}

	err = InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "global", nil)
	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("InstallHooks 错误 = %v，期望 ConflictError", err)
	}
	if !strings.Contains(err.Error(), "workspace") {
		t.Fatalf("冲突错误应提示 workspace 安装选项: %v", err)
	}
	data, readErr := os.ReadFile(foreign)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != foreignContent {
		t.Fatalf("冲突文件被修改: %q", data)
	}
	// 预检失败时不得写入任何其他自有脚本。
	if _, statErr := os.Stat(filepath.Join(hooksDir, hookFileName("TaskStart", runtime.GOOS))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("冲突时不应写入其他脚本: %v", statErr)
	}
	if _, statErr := os.Stat(ManifestPath(stateDir)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("冲突时不应写 manifest: %v", statErr)
	}
}

func TestInstallHooksRejectsUnknownEvent(t *testing.T) {
	home, stateDir := newTestHome(t)
	err := InstallHooks(home, stateDir, testExe, testConfig, []string{"../../evil"}, "global", nil)
	if err == nil {
		t.Fatal("未知事件名应被拒绝")
	}
	if _, statErr := os.Stat(ManifestPath(stateDir)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("拒绝时不应写 manifest")
	}
}

func TestInstallHooksWorkspaceScope(t *testing.T) {
	home, stateDir := newTestHome(t)
	workspace := t.TempDir()
	if err := InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "workspace", []string{workspace}); err != nil {
		t.Fatalf("InstallHooks workspace: %v", err)
	}
	dir := filepath.Join(workspace, ".clinerules", "hooks")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取 workspace hooks: %v", err)
	}
	if len(entries) != 6 {
		t.Fatalf("workspace hooks = %d 个", len(entries))
	}
	if _, err := os.Stat(filepath.Join(home, "Documents", "Cline", "Hooks")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("workspace 模式不应写全局目录: %v", err)
	}
	manifest, err := ReadManifest(ManifestPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.HooksDir != dir {
		t.Fatalf("manifest.HooksDir = %q，期望 %q", manifest.HooksDir, dir)
	}
}

func TestUninstallHooksRemovesOnlyOwnedMatchingFiles(t *testing.T) {
	home, stateDir := newTestHome(t)
	if err := InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "global", nil); err != nil {
		t.Fatal(err)
	}
	hooksDir, _ := HooksDir(home)
	tampered := filepath.Join(hooksDir, hookFileName("PostToolUse", runtime.GOOS))
	data, err := os.ReadFile(tampered)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tampered, append(data, []byte("# user edit\n")...), 0o755); err != nil {
		t.Fatal(err)
	}

	err = UninstallHooks(home, stateDir)
	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("UninstallHooks 错误 = %v，期望 ConflictError", err)
	}
	if _, statErr := os.Stat(tampered); statErr != nil {
		t.Fatalf("被修改的文件不应删除: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(hooksDir, hookFileName("PreToolUse", runtime.GOOS))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("未修改的自有脚本应删除: %v", statErr)
	}
	if _, statErr := os.Stat(ManifestPath(stateDir)); statErr != nil {
		t.Fatalf("存在冲突时应保留 manifest 以便重试: %v", statErr)
	}

	// 消除冲突后再次卸载应成功并清理 Axivow 创建的空目录和 manifest。
	if err := os.Remove(tampered); err != nil {
		t.Fatal(err)
	}
	if err := UninstallHooks(home, stateDir); err != nil {
		t.Fatalf("第二次 UninstallHooks: %v", err)
	}
	if _, statErr := os.Stat(hooksDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("Axivow 创建的空 Hooks 目录应删除: %v", statErr)
	}
	if _, statErr := os.Stat(ManifestPath(stateDir)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("manifest 应删除: %v", statErr)
	}
}

func TestHooksEnabledManagedWriteAndRestore(t *testing.T) {
	home, stateDir := newTestHome(t)
	statePath := GlobalStatePath(home)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	const original = `{"hooksEnabled": false, "otherKey": {"nested": 1}}`
	if err := os.WriteFile(statePath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "global", nil, InstallOptions{ManageHooksEnabled: true}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	enabled, known := ReadHooksEnabled(home)
	if !known || !enabled {
		t.Fatalf("hooksEnabled 应被改为 true，得到 %v/%v", enabled, known)
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	if _, ok := root["otherKey"]; !ok {
		t.Fatal("写入时应保留未知键 otherKey")
	}

	manifest, err := ReadManifest(ManifestPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.HooksEnabledBefore {
		t.Fatal("manifest 应记录原始值 false")
	}
	if !manifest.HooksEnabledChanged {
		t.Fatal("manifest 应记录 Axivow 修改过 hooksEnabled")
	}

	if err := UninstallHooks(home, stateDir); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	enabled, known = ReadHooksEnabled(home)
	if !known || enabled {
		t.Fatalf("卸载应恢复 hooksEnabled=false，得到 %v/%v", enabled, known)
	}
	data, err = os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "otherKey") {
		t.Fatalf("恢复时不应丢失未知键: %s", data)
	}
}

func TestInstallHooksDoesNotTouchHooksEnabledByDefault(t *testing.T) {
	home, stateDir := newTestHome(t)
	statePath := GlobalStatePath(home)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	const original = `{"hooksEnabled": false}`
	if err := os.WriteFile(statePath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "global", nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("默认安装不应改写 globalState.json: %s", data)
	}
	manifest, err := ReadManifest(ManifestPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.HooksEnabledBefore || manifest.HooksEnabledChanged {
		t.Fatalf("manifest hooksEnabled 字段错误: %+v", manifest)
	}
	if err := UninstallHooks(home, stateDir); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("卸载不应改动用户 hooksEnabled: %s", data)
	}
}

func TestReadHooksEnabledDefaultsAndMissingKey(t *testing.T) {
	home := t.TempDir()
	enabled, known := ReadHooksEnabled(home)
	if !enabled || !known {
		t.Fatalf("缺少文件时 hooksEnabled 应为 true/known，得到 %v/%v", enabled, known)
	}
	statePath := GlobalStatePath(home)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte(`{"other": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	enabled, known = ReadHooksEnabled(home)
	if !enabled || !known {
		t.Fatalf("缺少键时 hooksEnabled 应为 true/known，得到 %v/%v", enabled, known)
	}
}

func TestCorruptGlobalStateIsAnExplicitError(t *testing.T) {
	home, stateDir := newTestHome(t)
	statePath := GlobalStatePath(home)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	const corrupt = "{not valid json"
	if err := os.WriteFile(statePath, []byte(corrupt), 0o600); err != nil {
		t.Fatal(err)
	}

	err := InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "global", nil, InstallOptions{ManageHooksEnabled: true})
	if err == nil {
		t.Fatal("损坏的 globalState.json 应返回明确错误")
	}
	data, readErr := os.ReadFile(statePath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != corrupt {
		t.Fatalf("损坏文件不应被覆盖: %s", data)
	}
	if _, statErr := os.Stat(filepath.Join(home, "Documents", "Cline", "Hooks", hookFileName("PreToolUse", runtime.GOOS))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("损坏时不应写入任何脚本")
	}
	if _, statErr := os.Stat(ManifestPath(stateDir)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("损坏时不应写 manifest")
	}
}

func TestHookScriptUnixTemplate(t *testing.T) {
	data := hookScriptFor("linux", "PreToolUse", "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml")
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("Unix 脚本行数 = %d: %q", len(lines), data)
	}
	if lines[0] != "#!/bin/sh" {
		t.Fatalf("第 1 行 = %q", lines[0])
	}
	if lines[1] != managedHookMarker {
		t.Fatalf("第 2 行 = %q", lines[1])
	}
	if lines[3] != "exec '/opt/axivow/axivow-agent' hook --config '/etc/axivow/agent.yaml' --agent cline --event PreToolUse" {
		t.Fatalf("exec 行 = %q", lines[3])
	}
}

func TestHookScriptWindowsTemplate(t *testing.T) {
	data := hookScriptFor("windows", "PreToolUse", `C:\Program Files\Axivow\axivow-agent.exe`, `C:\ProgramData\Axivow\agent.yaml`)
	text := string(data)
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if lines[1] != managedHookMarker {
		t.Fatalf("第 2 行 = %q，期望 marker", lines[1])
	}
	if !strings.Contains(text, "$ErrorActionPreference = 'Stop'") {
		t.Fatalf("缺少 ErrorActionPreference: %s", text)
	}
	if !strings.Contains(text, `& 'C:\Program Files\Axivow\axivow-agent.exe' hook --config 'C:\ProgramData\Axivow\agent.yaml' --agent cline --event PreToolUse`) {
		t.Fatalf("缺少 PowerShell 调用: %s", text)
	}
	if !strings.HasSuffix(text, "exit $LASTEXITCODE\n") {
		t.Fatalf("缺少 exit $LASTEXITCODE: %s", text)
	}
	if hookFileName("PreToolUse", "windows") != "PreToolUse.ps1" {
		t.Fatalf("Windows 文件名 = %q", hookFileName("PreToolUse", "windows"))
	}
	if hookFileName("PreToolUse", "darwin") != "PreToolUse" {
		t.Fatalf("Unix 文件名 = %q", hookFileName("PreToolUse", "darwin"))
	}
}

func TestVerifyManagedHook(t *testing.T) {
	home := t.TempDir()
	ownedPath := filepath.Join(home, "owned")
	if err := os.WriteFile(ownedPath, HookScript("PreToolUse", testExe, testConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	owned, err := VerifyManagedHook(ownedPath)
	if err != nil || !owned {
		t.Fatalf("VerifyManagedHook = %v/%v，期望 owned", owned, err)
	}

	foreignPath := filepath.Join(home, "foreign")
	if err := os.WriteFile(foreignPath, []byte("#!/bin/sh\necho hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	owned, err = VerifyManagedHook(foreignPath)
	if err != nil || owned {
		t.Fatalf("VerifyManagedHook = %v/%v，期望 not owned", owned, err)
	}

	missingPath := filepath.Join(home, "missing")
	owned, err = VerifyManagedHook(missingPath)
	if err != nil || owned {
		t.Fatalf("缺失文件 = %v/%v，期望 not owned 且无错误", owned, err)
	}
}

func TestManifestTimestampIsUTC(t *testing.T) {
	home, stateDir := newTestHome(t)
	if err := InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "global", nil); err != nil {
		t.Fatal(err)
	}
	manifest, err := ReadManifest(ManifestPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.InstalledAt.Location() != time.UTC {
		t.Fatalf("installed_at 应为 UTC: %v", manifest.InstalledAt)
	}
	if time.Since(manifest.InstalledAt) > time.Minute {
		t.Fatalf("installed_at 时间异常: %v", manifest.InstalledAt)
	}
}
