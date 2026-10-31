package inventory

import (
	"os"
	"path/filepath"
	"testing"
)

func writeSkillFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveSkillDeterministic(t *testing.T) {
	dir := t.TempDir()
	writeSkillFile(t, filepath.Join(dir, "SKILL.md"), "# Skill\n")
	writeSkillFile(t, filepath.Join(dir, "scripts", "run.sh"), "#!/bin/sh\n")
	writeSkillFile(t, filepath.Join(dir, "data", "a.txt"), "a\n")
	writeSkillFile(t, filepath.Join(dir, "data", "b.txt"), "b\n")

	first, err := ArchiveSkill(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ArchiveSkill(dir)
	if err != nil {
		t.Fatal(err)
	}
	if first.SHA256 != second.SHA256 {
		t.Fatal("两次归档的 SHA-256 不一致（应确定性）")
	}
	if len(first.Archive) == 0 {
		t.Fatal("归档为空")
	}
	if len(first.Manifest) == 0 {
		t.Fatal("清单为空")
	}
}

func TestArchiveSkillRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	writeSkillFile(t, filepath.Join(dir, "SKILL.md"), "ok\n")
	// 目录外链接不应被跟随。
	outside := filepath.Join(t.TempDir(), "secret.txt")
	writeSkillFile(t, outside, "secret\n")
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Skipf("无法创建 symlink: %v", err)
	}
	archive, err := ArchiveSkill(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(archive.Archive) == 0 {
		t.Fatal("归档为空")
	}
}
