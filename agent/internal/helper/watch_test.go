package helper

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExecutableChanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "axivow-agent")
	if err := os.WriteFile(path, []byte("one"), 0o755); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if executableChanged(before, before) {
		t.Fatal("同一快照不应判定为变化")
	}

	// 大小变化。
	if err := os.WriteFile(path, []byte("a longer binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !executableChanged(before, after) {
		t.Fatal("大小变化应判定为已替换")
	}

	// 相同大小但修改时间变化（原子覆盖写）。
	if err := os.Chtimes(path, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	older, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !executableChanged(after, older) {
		t.Fatal("修改时间变化应判定为已替换")
	}

	if executableChanged(nil, after) || executableChanged(after, nil) {
		t.Fatal("nil FileInfo 不应判定为变化")
	}
}
