package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
)

// modsNeedsInstallFixture installs the Settings Hooks for the detected client
// version and returns options whose Hook fast path is clean, so the test only
// exercises the Mods status decision.
func modsNeedsInstallFixture(t *testing.T) (InstallOptions, string) {
	t.Helper()
	dir := t.TempDir()
	opts := InstallOptions{
		Home:             filepath.Join(dir, "home"),
		ExePath:          filepath.Join(dir, "axivow-agent"),
		AxivowConfigPath: filepath.Join(dir, "home", ".axivow", "agent.yaml"),
		SettingsPath:     filepath.Join(dir, "home", ".claude", "settings.json"),
		ProductStatePath: filepath.Join(dir, "state", "mods-bridge.json"),
	}
	if err := os.MkdirAll(filepath.Dir(opts.SettingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	install := claudecode.InstallationSurface(opts.Home)
	if err := claudecode.Install(opts.SettingsPath, opts.ExePath, opts.AxivowConfigPath, install.Version); err != nil {
		t.Fatalf("写入 Hook 夹具: %v", err)
	}
	return opts, install.Version
}

func writeModsStatus(t *testing.T, opts InstallOptions, status claudecode.ModsInstallStatus) {
	t.Helper()
	path := claudecode.ModsStatusPath(opts.ProductStatePath)
	if err := claudecode.WriteModsStatus(path, status); err != nil {
		t.Fatal(err)
	}
}

// Mods 安装失败必须触发重试：只 stat 状态文件会把 failed 当作已安装。
func TestClaudeCodeNeedsInstallRetriesFailedMods(t *testing.T) {
	opts, version := modsNeedsInstallFixture(t)
	writeModsStatus(t, opts, claudecode.ModsInstallStatus{State: claudecode.ModsStateFailed, ProductVersion: version})
	if !(&ClaudeCode{}).NeedsInstall(opts) {
		t.Fatal("state=failed 时必须重试安装")
	}
}

// 客户端升级后 v2 状态记录的 ProductVersion 与当前探测版本不一致，必须重试。
func TestClaudeCodeNeedsInstallRetriesVersionChange(t *testing.T) {
	opts, version := modsNeedsInstallFixture(t)
	for _, state := range []string{claudecode.ModsStateInstalled, claudecode.ModsStateUnsupported} {
		writeModsStatus(t, opts, claudecode.ModsInstallStatus{State: state, ProductVersion: version + "-old"})
		if !(&ClaudeCode{}).NeedsInstall(opts) {
			t.Fatalf("state=%s 且客户端版本变化时必须重试", state)
		}
	}
}

// 正常状态（installed/unsupported 且版本一致）跳过完整安装。
func TestClaudeCodeNeedsInstallSkipsCurrentModsState(t *testing.T) {
	opts, version := modsNeedsInstallFixture(t)
	for _, state := range []string{claudecode.ModsStateInstalled, claudecode.ModsStateUnsupported} {
		writeModsStatus(t, opts, claudecode.ModsInstallStatus{State: state, ProductVersion: version})
		if (&ClaudeCode{}).NeedsInstall(opts) {
			t.Fatalf("state=%s 且版本一致时不应重装", state)
		}
	}
}

// 状态文件损坏或缺失都无法证明 Mods 已安装，必须重试。
func TestClaudeCodeNeedsInstallRetriesUnreadableStatus(t *testing.T) {
	opts, _ := modsNeedsInstallFixture(t)
	statusPath := claudecode.ModsStatusPath(opts.ProductStatePath)
	if err := os.MkdirAll(filepath.Dir(statusPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statusPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !(&ClaudeCode{}).NeedsInstall(opts) {
		t.Fatal("损坏的状态文件必须触发重试")
	}
	if err := os.Remove(statusPath); err != nil {
		t.Fatal(err)
	}
	if !(&ClaudeCode{}).NeedsInstall(opts) {
		t.Fatal("缺失的状态文件必须触发重试")
	}
}
