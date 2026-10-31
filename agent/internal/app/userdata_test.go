package app

import (
	"os"
	"path/filepath"
	"testing"
)

// 卸载只清理 Axivow 自有的用户运行文件（事件 spool、会话记录、身份材料），
// 保留 ~/.axivow 下未知的用户文件。
func TestRemoveUserRuntimeFilesKeepsUnknownFiles(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, ".axivow")

	owned := []string{
		filepath.Join(base, "events.jsonl"),
		filepath.Join(base, "sessions", "s1.json"),
		filepath.Join(base, "identity", "agent.json"),
	}
	for _, path := range owned {
		writeCleanupTestFile(t, path)
	}
	unknown := []string{
		filepath.Join(base, "agent.yaml"),
		filepath.Join(base, "user-notes.txt"),
		filepath.Join(base, "sessions-backup", "keep.json"),
	}
	for _, path := range unknown {
		writeCleanupTestFile(t, path)
	}

	if err := RemoveUserRuntimeFiles(home); err != nil {
		t.Fatalf("RemoveUserRuntimeFiles: %v", err)
	}
	for _, path := range owned {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("Axivow 自有文件仍存在: %s（err=%v）", path, err)
		}
	}
	for _, path := range unknown {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("未知用户文件不应被删除: %s（err=%v）", path, err)
		}
	}
	if _, err := os.Stat(base); err != nil {
		t.Fatalf(".axivow 目录本身不应被删除: %v", err)
	}
	// 幂等：重复执行不报错。
	if err := RemoveUserRuntimeFiles(home); err != nil {
		t.Fatalf("重复执行: %v", err)
	}
}

// 空 home（无法定位用户目录）时是显式 no-op。
func TestRemoveUserRuntimeFilesEmptyHomeIsNoop(t *testing.T) {
	if err := RemoveUserRuntimeFiles(""); err != nil {
		t.Fatalf("空 home 应 no-op: %v", err)
	}
}

func writeCleanupTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}
