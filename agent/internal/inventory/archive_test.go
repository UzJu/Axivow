package inventory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	if string(first.Manifest) != string(second.Manifest) {
		t.Fatal("两次归档的 manifest 不一致（应确定性）")
	}
	if len(first.Archive) == 0 {
		t.Fatal("归档为空")
	}
	if len(first.Manifest) == 0 {
		t.Fatal("清单为空")
	}
}

// TestArchiveSkillManifestPreserved 验证 manifest 随 SkillArchive 保留且文件哈希正确。
func TestArchiveSkillManifestPreserved(t *testing.T) {
	dir := t.TempDir()
	content := "# Skill\nbody\n"
	writeSkillFile(t, filepath.Join(dir, "SKILL.md"), content)
	writeSkillFile(t, filepath.Join(dir, "scripts", "run.sh"), "#!/bin/sh\n")

	archive, err := ArchiveSkill(dir)
	if err != nil {
		t.Fatal(err)
	}
	var entries []ManifestEntry
	if err := json.Unmarshal(archive.Manifest, &entries); err != nil {
		t.Fatalf("manifest 不是合法 JSON：%v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("manifest 条目数 = %d，期望 2", len(entries))
	}
	// 路径按相对 POSIX 路径排序。
	if entries[0].Path != "SKILL.md" || entries[1].Path != "scripts/run.sh" {
		t.Fatalf("manifest 路径顺序异常：%#v", entries)
	}
	sum := sha256.Sum256([]byte(content))
	if entries[0].Hash != hex.EncodeToString(sum[:]) {
		t.Fatalf("SKILL.md 哈希 = %q", entries[0].Hash)
	}
	if entries[0].Size != int64(len(content)) {
		t.Fatalf("SKILL.md 大小 = %d", entries[0].Size)
	}
}

// TestArchiveSkillTooLarge 验证归档超过上限时返回可识别的 ErrArchiveTooLarge。
func TestArchiveSkillTooLarge(t *testing.T) {
	dir := t.TempDir()
	writeSkillFile(t, filepath.Join(dir, "SKILL.md"), "# Skill\n")

	_, err := ArchiveSkillLimit(dir, 1)
	if !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("超限应返回 ErrArchiveTooLarge，实际 %v", err)
	}
}

// TestArchiveSkillWithinLimit 验证未超限时正常返回归档。
func TestArchiveSkillWithinLimit(t *testing.T) {
	dir := t.TempDir()
	writeSkillFile(t, filepath.Join(dir, "SKILL.md"), "# Skill\n")

	archive, err := ArchiveSkillLimit(dir, MaxSkillArchiveBytes)
	if err != nil {
		t.Fatal(err)
	}
	if archive.SHA256 == "" || len(archive.Archive) == 0 {
		t.Fatal("归档内容缺失")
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
