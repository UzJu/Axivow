package execpaths

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBinDirsIncludeWindowsNPM(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(home, "AppData", "Roaming", "npm")
	for _, dir := range BinDirs(home, "windows") {
		if dir == want {
			return
		}
	}
	t.Fatalf("Windows npm bin 目录缺失：%v", BinDirs(home, "windows"))
}

func TestNodeModuleRootsIncludeVersionManagerPaths(t *testing.T) {
	home := t.TempDir()
	npmRoot := filepath.Join(home, ".npm", "lib", "node_modules")
	nvmRoot := filepath.Join(home, ".nvm", "versions", "node", "v20.0.0", "lib", "node_modules")
	for _, dir := range []string{npmRoot, nvmRoot} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	roots := NodeModuleRoots(home, "linux")
	for _, want := range []string{npmRoot, nvmRoot} {
		found := false
		for _, root := range roots {
			if root == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("缺少 %s：%v", want, roots)
		}
	}
	windowsRoot := filepath.Join(home, "AppData", "Roaming", "npm", "node_modules")
	for _, root := range roots {
		if root == windowsRoot {
			t.Fatalf("非 Windows 不应包含 Windows 根目录：%v", roots)
		}
	}
}

func TestVersionCommandWindowsShimUsesInterpreter(t *testing.T) {
	// 不执行命令，只检查构造出的 argv：Windows 的 .cmd/.bat 必须经 ComSpec
	// 解释器启动，否则 CreateProcess 会失败。
	t.Setenv("ComSpec", "cmd.exe")
	path := `C:\Users\a\AppData\Roaming\npm\codex.cmd`
	cmd := VersionCommand(context.Background(), path, "windows")
	if !strings.EqualFold(cmd.Args[0], "cmd.exe") {
		t.Fatalf("解释器 = %q，期望 cmd.exe", cmd.Args[0])
	}
	if filepath.Base(cmd.Path) != "cmd.exe" {
		t.Fatalf("cmd.Path = %q，期望解析到 cmd.exe", cmd.Path)
	}
	if len(cmd.Args) < 4 || cmd.Args[1] != "/c" || cmd.Args[2] != path {
		t.Fatalf("argv = %#v，期望 /c %s --version", cmd.Args, path)
	}
	if cmd.Args[len(cmd.Args)-1] != "--version" {
		t.Fatalf("argv 末尾 = %q，期望 --version", cmd.Args[len(cmd.Args)-1])
	}
}

func TestVersionCommandExecutesNativeBinaryDirectly(t *testing.T) {
	path := filepath.Join("/usr", "local", "bin", "codex")
	cmd := VersionCommand(context.Background(), path, "linux")
	want := []string{path, "--version"}
	if strings.Join(cmd.Args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("argv = %#v，期望 %#v", cmd.Args, want)
	}
}

func TestCandidatesOnWindowsCoverShims(t *testing.T) {
	got := Candidates(`C:\Users\a\AppData\Roaming\npm`, "codex", "windows")
	for _, want := range []string{"codex.exe", "codex.cmd", "codex.bat"} {
		found := false
		for _, got := range got {
			if filepath.Base(got) == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺少 %s：%v", want, got)
		}
	}
}
