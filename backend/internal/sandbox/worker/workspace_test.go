package worker

import (
	"os"
	"path/filepath"
	"testing"
)

func newHostExecutor(t *testing.T) (*Executor, string) {
	t.Helper()
	root := t.TempDir()
	base := filepath.Join(root, "sb-1")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	return &Executor{workspaceRoot: root}, base
}

func TestHostFileReadWriteList(t *testing.T) {
	e, base := newHostExecutor(t)
	if _, err := e.writeFileHost("sb-1", "/workspace/dir/a.txt", []byte("hello")); err == nil {
		t.Fatal("父目录不存在时应失败")
	}
	if err := os.Mkdir(filepath.Join(base, "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := e.writeFileHost("sb-1", "/workspace/dir/a.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	content, err := e.readFileHost("sb-1", "/workspace/dir/a.txt")
	if err != nil || string(content.Content) != "hello" {
		t.Fatalf("content=%q err=%v", content.Content, err)
	}
	entries, err := e.listFilesHost("sb-1", "/workspace/dir")
	if err != nil || len(entries) != 1 || entries[0].Name != "a.txt" {
		t.Fatalf("entries=%+v err=%v", entries, err)
	}
}

func TestHostFileRejectsSymlinkEscape(t *testing.T) {
	e, base := newHostExecutor(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "link")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := e.readFileHost("sb-1", "/workspace/link/secret"); err == nil {
		t.Fatal("符号链接逃出工作区必须拒绝")
	}
	if _, err := e.listFilesHost("sb-1", "/workspace/link"); err == nil {
		t.Fatal("目录符号链接逃出工作区必须拒绝")
	}
}
