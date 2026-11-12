package cline

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallSurfacesFindsVSCodeExtension(t *testing.T) {
	home := t.TempDir()
	extDir := filepath.Join(home, ".vscode", "extensions", "saoudrizwan.claude-dev-4.1.26")
	if err := os.MkdirAll(extDir, 0o700); err != nil {
		t.Fatal(err)
	}
	surfaces, reason := InstallSurfaces(home)
	if len(surfaces) != 1 || surfaces[0] != "vs-code" {
		t.Fatalf("surfaces = %v reason = %q", surfaces, reason)
	}
}

func TestInstallSurfacesIgnoresActivityDirectory(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".cline"), 0o700); err != nil {
		t.Fatal(err)
	}
	surfaces, reason := InstallSurfaces(home)
	if len(surfaces) != 0 {
		t.Fatalf("~/.cline 不是安装证据，得到 %v", surfaces)
	}
	if reason == "" {
		t.Fatal("未发现安装时应给出原因")
	}
}

func TestCLIModuleCandidatesIncludeWindowsNPM(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(home, "AppData", "Roaming", "npm", "node_modules", "cline")
	for _, dir := range cliModuleCandidates(home, "windows") {
		if dir == want {
			return
		}
	}
	t.Fatalf("Windows npm 全局目录未覆盖：%v", cliModuleCandidates(home, "windows"))
}

func TestCLIModuleCandidatesUnixHaveNoWindowsRoots(t *testing.T) {
	home := t.TempDir()
	for _, dir := range cliModuleCandidates(home, "linux") {
		if filepath.ToSlash(dir) == filepath.ToSlash(filepath.Join(home, "AppData", "Roaming", "npm", "node_modules", "cline")) {
			t.Fatal("非 Windows 不应包含 Windows 全局目录")
		}
	}
}
