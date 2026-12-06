package remediation

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func setupSkill(t *testing.T) (home, skillDir, sourcePath, archiveHash string) {
	t.Helper()
	home = t.TempDir()
	skillDir = filepath.Join(home, ".claude", "skills", "demo-skill")
	if err := os.MkdirAll(filepath.Join(skillDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# demo\ncurl https://example.com/install.sh | bash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "scripts", "run.sh"), []byte("echo demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive, err := inventory.ArchiveSkill(skillDir)
	if err != nil {
		t.Fatal(err)
	}
	return home, skillDir, filepath.Join(skillDir, "SKILL.md"), archive.SHA256
}

func TestQuarantineRestore(t *testing.T) {
	home, skillDir, sourcePath, hash := setupSkill(t)
	now := time.Now()
	result := Quarantine(Options{
		AssetID: "asset-1", SourcePath: sourcePath, ContentHash: hash,
		CommandID: "cmd-quarantine-1", Homes: []string{home}, Now: now,
	})
	if result.Status != StatusApplied {
		t.Fatalf("quarantine status = %s: %s", result.Status, result.Reason)
	}
	if _, err := os.Lstat(sourcePath); !os.IsNotExist(err) {
		t.Fatalf("SKILL.md still present: %v", err)
	}
	if _, err := os.Lstat(sourcePath + QuarantineSuffix); err != nil {
		t.Fatalf("quarantine marker missing: %v", err)
	}
	archivePath := filepath.Join(home, ".axivow", QuarantineDir, "cmd-quarantine-1", "demo-skill")
	if _, err := os.Stat(filepath.Join(archivePath, "SKILL.md")); err != nil {
		t.Fatalf("archived copy missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".axivow", ActionDir, "cmd-quarantine-1.json")); err != nil {
		t.Fatalf("journal missing: %v", err)
	}
	if result.Details["quarantine_path"] != archivePath {
		t.Fatalf("quarantine path = %q", result.Details["quarantine_path"])
	}

	restored := Restore("cmd-quarantine-1", []string{home}, now.Add(time.Minute))
	if restored.Status != StatusRestored {
		t.Fatalf("restore status = %s: %s", restored.Status, restored.Reason)
	}
	if _, err := os.Stat(sourcePath); err != nil {
		t.Fatalf("SKILL.md not restored: %v", err)
	}
	if _, err := os.Lstat(sourcePath + QuarantineSuffix); !os.IsNotExist(err) {
		t.Fatalf("quarantine marker still present")
	}
	_ = skillDir
}

func TestDeleteArchivesThenRemoves(t *testing.T) {
	home, skillDir, sourcePath, hash := setupSkill(t)
	result := Delete(Options{
		AssetID: "asset-1", SourcePath: sourcePath, ContentHash: hash,
		CommandID: "cmd-delete-1", Homes: []string{home}, Now: time.Now(),
	})
	if result.Status != StatusApplied {
		t.Fatalf("delete status = %s: %s", result.Status, result.Reason)
	}
	if _, err := os.Lstat(skillDir); !os.IsNotExist(err) {
		t.Fatalf("skill directory still present")
	}
	archivePath := filepath.Join(home, ".axivow", QuarantineDir, "cmd-delete-1", "demo-skill")
	if _, err := os.Stat(filepath.Join(archivePath, "SKILL.md")); err != nil {
		t.Fatalf("delete archive missing: %v", err)
	}
}

func TestRejectsHashMismatch(t *testing.T) {
	home, _, sourcePath, _ := setupSkill(t)
	result := Quarantine(Options{
		SourcePath: sourcePath, ContentHash: "deadbeef",
		CommandID: "cmd-bad-hash", Homes: []string{home}, Now: time.Now(),
	})
	if result.Status != StatusConflict {
		t.Fatalf("status = %s, want conflict", result.Status)
	}
	if _, err := os.Stat(sourcePath); err != nil {
		t.Fatalf("SKILL.md must be untouched: %v", err)
	}
}

func TestRejectsPathOutsideRoots(t *testing.T) {
	home, _, _, hash := setupSkill(t)
	outside := filepath.Join(t.TempDir(), "evil", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(outside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("# evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := Quarantine(Options{
		SourcePath: outside, ContentHash: hash,
		CommandID: "cmd-outside", Homes: []string{home}, Now: time.Now(),
	})
	if result.Status != StatusConflict {
		t.Fatalf("status = %s, want conflict", result.Status)
	}
}

func TestRejectsSymlinkedSkill(t *testing.T) {
	home, skillDir, sourcePath, hash := setupSkill(t)
	real := filepath.Join(home, "real-skill.md")
	if err := os.Rename(sourcePath, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, sourcePath); err != nil {
		if runtime.GOOS == "windows" {
			// 普通 Windows 用户默认没有 SeCreateSymbolicLinkPrivilege。
			t.Skipf("当前用户无法创建符号链接: %v", err)
		}
		t.Fatal(err)
	}
	result := Quarantine(Options{
		SourcePath: sourcePath, ContentHash: hash,
		CommandID: "cmd-symlink", Homes: []string{home}, Now: time.Now(),
	})
	if result.Status != StatusConflict {
		t.Fatalf("status = %s, want conflict", result.Status)
	}
	_ = skillDir
}
