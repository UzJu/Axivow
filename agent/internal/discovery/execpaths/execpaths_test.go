package execpaths

import (
	"os"
	"path/filepath"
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
