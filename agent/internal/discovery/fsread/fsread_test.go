package fsread

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadFileReturnsRegularFileContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	data, err := ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != `{"ok":true}` {
		t.Fatalf("内容 = %q", data)
	}
}

func TestReadFileRejectsFilesAboveLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "huge.json")
	if err := os.WriteFile(path, make([]byte, DefaultMaxBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := ReadFile(path); err == nil || !strings.Contains(err.Error(), ErrTooLarge.Error()) {
		t.Fatalf("超限文件未拒绝: %v", err)
	}
}

func TestReadFileRejectsNonRegularFiles(t *testing.T) {
	// A directory is the portable stand-in for "not a regular file": FIFOs and
	// devices block or never end, which is exactly what this guard prevents.
	if _, err := ReadFile(t.TempDir()); err == nil || !strings.Contains(err.Error(), ErrNotRegular.Error()) {
		t.Fatalf("目录未拒绝: %v", err)
	}
}

func TestReadFileFollowsSymlinkToRegularFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.json")
	if err := os.WriteFile(target, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("创建符号链接失败: %v", err)
	}

	data, err := ReadFile(link)
	if err != nil {
		t.Fatalf("ReadFile(symlink): %v", err)
	}
	if string(data) != "ok" {
		t.Fatalf("内容 = %q", data)
	}
}
