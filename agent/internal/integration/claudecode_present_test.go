package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
)

func TestClaudeCodePresentOnlyForUsersWithProduct(t *testing.T) {
	cc := &ClaudeCode{}

	empty := t.TempDir()
	// 机器级安装（例如 Homebrew 的 /opt/homebrew/bin/claude）对每个 home 都视为
	// 已安装；只有不存在任何安装表面时才要求 Present 为 false。
	if len(claudecode.InstalledSurfaces(empty)) == 0 && cc.Present(empty) {
		t.Fatalf("无任何安装表面的 home 不应判定为已安装 Claude Code")
	}
	if cc.Present("") {
		t.Fatalf("空字符串 home 不应判定为已安装")
	}

	// 已使用过 Claude Code 的用户会有 ~/.claude 目录。
	used := t.TempDir()
	if err := os.MkdirAll(filepath.Join(used, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !cc.Present(used) {
		t.Fatalf("存在 ~/.claude 的用户应判定为已安装")
	}

	// 只有 settings.json 也算（例如目录被迁移）。
	settingsOnly := t.TempDir()
	if err := os.MkdirAll(filepath.Join(settingsOnly, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settingsOnly, ".claude", "settings.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !cc.Present(settingsOnly) {
		t.Fatalf("存在 settings.json 的用户应判定为已安装")
	}
}

func TestClaudeCodePrepareHomeCreatesProductDirs(t *testing.T) {
	home := t.TempDir()
	cc := &ClaudeCode{}
	if err := cc.PrepareHome(home); err != nil {
		t.Fatalf("PrepareHome: %v", err)
	}
	for _, dir := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".claude", "skills"),
	} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("%s 未创建: %v", dir, err)
		}
		if !info.IsDir() {
			t.Fatalf("%s 不是目录", dir)
		}
	}
	// 已存在目录不能被改写或报错。
	if err := cc.PrepareHome(home); err != nil {
		t.Fatalf("重复 PrepareHome: %v", err)
	}
}

func TestClaudeCodeInstallPerUser(t *testing.T) {
	if !(&ClaudeCode{}).InstallPerUser() {
		t.Fatalf("Claude Code 应声明为逐用户安装")
	}
}
