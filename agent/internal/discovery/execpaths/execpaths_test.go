package execpaths

import (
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
