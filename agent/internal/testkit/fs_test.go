package testkit_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/testkit"
)

func TestOSFSRoundTrip(t *testing.T) {
	fs := testkit.OSFS{}
	dir := t.TempDir()
	sub := filepath.Join(dir, "queue")
	if err := fs.MkdirAll(sub, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	path := filepath.Join(sub, "state.bin")
	if err := fs.WriteFile(path, []byte("payload"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, err := fs.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "payload" {
		t.Fatalf("ReadFile = %q", got)
	}

	info, err := fs.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size() != int64(len("payload")) {
		t.Fatalf("Stat size = %d", info.Size())
	}

	dst := filepath.Join(sub, "state.next")
	if err := fs.Rename(path, dst); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("Rename 后旧路径仍存在: %v", err)
	}
	if err := fs.Remove(dst); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := fs.SyncDir(sub); err != nil {
		t.Fatalf("SyncDir: %v", err)
	}
}

func TestOSFSFileOps(t *testing.T) {
	fs := testkit.OSFS{}
	dir := t.TempDir()
	path := filepath.Join(dir, "append.log")

	f, err := fs.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if _, err := f.Write([]byte("abc")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := f.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if f.Name() == "" {
		t.Fatal("Name 为空")
	}
	if err := f.Truncate(2); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	rf, err := fs.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rf.Close()
	buf := make([]byte, 2)
	n, err := rf.ReadAt(buf, 0)
	if err != nil || n != 2 || string(buf) != "ab" {
		t.Fatalf("ReadAt n=%d err=%v buf=%q", n, err, buf)
	}

	entries, err := fs.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "append.log" {
		t.Fatalf("ReadDir = %v", entries)
	}

	tf, err := fs.CreateTemp(dir, ".tmp-*")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer tf.Close()
	if filepath.Dir(tf.Name()) != dir {
		t.Fatalf("CreateTemp dir = %s", filepath.Dir(tf.Name()))
	}
}
