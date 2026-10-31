//go:build windows

package claudecode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWindowsClaudeCandidateOrder 锁定 Windows 候选搜索顺序。测试只在
// Windows 上编译运行；macOS 主机未执行该用例。
func TestWindowsClaudeCandidateOrder(t *testing.T) {
	home := `C:\Users\alice`
	appData := `C:\Users\alice\AppData\Roaming`
	localAppData := `C:\Users\alice\AppData\Local`
	programFiles := `C:\Program Files`
	got := windowsClaudeCandidates(home, appData, localAppData, programFiles)
	want := []string{
		filepath.Join(appData, "npm", "claude.cmd"),
		filepath.Join(appData, "npm", "claude.exe"),
		filepath.Join(localAppData, "Programs", "claude", "claude.exe"),
		filepath.Join(home, ".local", "bin", "claude.exe"),
		filepath.Join(programFiles, "Claude", "claude.exe"),
	}
	if len(got) != len(want) {
		t.Fatalf("候选数量 = %d，期望 %d：%v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("候选[%d] = %q，期望 %q", i, got[i], want[i])
		}
	}
}

func TestWindowsClaudeCandidatesSkipEmptyBaseDirs(t *testing.T) {
	if got := windowsClaudeCandidates("", "", "", ""); len(got) != 0 {
		t.Errorf("基础目录为空时不应生成候选，实际 %v", got)
	}
}

// TestWindowsResolveClaudeCmdBinary 在临时目录构造 %APPDATA%\npm\claude.cmd，
// 验证解析返回该路径而不是被目录或缺失项遮蔽。
func TestWindowsResolveClaudeCmdBinary(t *testing.T) {
	home := filepath.Join(t.TempDir(), "alice")
	appData := filepath.Join(home, "AppData", "Roaming")
	npmDir := filepath.Join(appData, "npm")
	if err := os.MkdirAll(npmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(npmDir, "claude.cmd")
	if err := os.WriteFile(launcher, []byte("@echo off\r\necho 2.1.287\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	candidates := windowsClaudeCandidates(home, appData, filepath.Join(home, "AppData", "Local"), `C:\Program Files`)
	if got := firstClaudeBinary(candidates); got != launcher {
		t.Errorf("解析 = %q，期望 %q", got, launcher)
	}
}

func TestBatchCmdLineQuotesPathsAndArgs(t *testing.T) {
	line := batchCmdLine(`C:\Program Files\Claude\claude.cmd`, []string{"--version"})
	want := `/d /s /c ""C:\Program Files\Claude\claude.cmd" "--version""`
	if line != want {
		t.Errorf("命令行为 %q，期望 %q", line, want)
	}
}

func TestBatchCmdLineDoublesEmbeddedQuotes(t *testing.T) {
	line := batchCmdLine(`C:\a"b\claude.cmd`, nil)
	if strings.Contains(line, `\"`) || strings.Contains(line, `"C:\a"b`) {
		t.Errorf("内嵌引号未被转义：%q", line)
	}
	if !strings.Contains(line, `"C:\a""b\claude.cmd"`) {
		t.Errorf("内嵌引号未按 cmd.exe 规则双写：%q", line)
	}
}

// TestClaudeCommandWrapsBatchLauncher 验证 .cmd 启动器经 cmd.exe /d /s /c 执行。
func TestClaudeCommandWrapsBatchLauncher(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude.cmd")
	if err := os.WriteFile(path, []byte("@echo off\r\necho 2.1.287\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := claudeCommand(path, "--version")
	if !strings.EqualFold(filepath.Base(cmd.Path), "cmd.exe") {
		t.Errorf("cmd.Path = %q，期望 cmd.exe", cmd.Path)
	}
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CmdLine == "" {
		t.Fatal("缺少 SysProcAttr.CmdLine，cmd.exe 将无法按预期解析参数")
	}
	if !strings.Contains(cmd.SysProcAttr.CmdLine, `"`+path+`"`) {
		t.Errorf("CmdLine 未包含带引号的启动器路径：%q", cmd.SysProcAttr.CmdLine)
	}
	if !strings.Contains(cmd.SysProcAttr.CmdLine, `"--version"`) {
		t.Errorf("CmdLine 未包含引号包裹的参数：%q", cmd.SysProcAttr.CmdLine)
	}
	if !strings.HasPrefix(cmd.SysProcAttr.CmdLine, "/d /s /c ") {
		t.Errorf("CmdLine 缺少 /d /s /c 前缀：%q", cmd.SysProcAttr.CmdLine)
	}
}

// TestClaudeCommandRunsExeDirectly 验证 .exe 不经过 cmd.exe。
func TestClaudeCommandRunsExeDirectly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude.exe")
	if err := os.WriteFile(path, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := claudeCommand(path, "--version")
	if cmd.Path != path {
		t.Errorf("cmd.Path = %q，期望 %q", cmd.Path, path)
	}
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.CmdLine != "" {
		t.Errorf(".exe 不应通过 cmd.exe 执行：%q", cmd.SysProcAttr.CmdLine)
	}
}

func TestIsBatchLauncherCaseInsensitive(t *testing.T) {
	for _, path := range []string{`C:\npm\claude.CMD`, `C:\npm\claude.Bat`} {
		if !isBatchLauncher(path) {
			t.Errorf("%q 应识别为批处理启动器", path)
		}
	}
	if isBatchLauncher(`C:\npm\claude.exe`) {
		t.Error(".exe 不应识别为批处理启动器")
	}
}
