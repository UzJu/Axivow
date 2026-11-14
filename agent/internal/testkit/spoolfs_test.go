package testkit_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/testkit"
)

// 下面四个接口镜像 W1 spool/fsops.go 的未导出接口方法集。适配器由 spool
// 包测试持有（见 runbook），testkit 这里只验证句柄结构兼容。
type appendHandle interface {
	Write(p []byte) (int, error)
	Sync() error
	Truncate(size int64) error
	Size() (int64, error)
	Close() error
}

type readHandle interface {
	ReadAt(p []byte, off int64) (int, error)
	Close() error
}

type tempHandle interface {
	appendHandle
	Name() string
}

type spoolFileOps interface {
	MkdirAll(path string, perm os.FileMode) error
	OpenAppend(path string) (appendHandle, error)
	OpenRead(path string) (readHandle, error)
	CreateTemp(dir, pattern string) (tempHandle, error)
	Rename(oldPath, newPath string) error
	Remove(path string) error
	ReadDir(path string) ([]string, error)
	Stat(path string) (size int64, exists bool, err error)
	SyncDir(path string) error
}

// spoolAdapter 是 spool 包测试需要持有的薄适配器示例：SpoolFS 返回具体句柄
// 类型，而 spool.fileOps 返回未导出接口，Go 不允许跨包协变返回类型，因此由
// 消费方包内做一次显式赋值。
type spoolAdapter struct{ inner *testkit.SpoolFS }

func (a spoolAdapter) MkdirAll(path string, perm os.FileMode) error {
	return a.inner.MkdirAll(path, perm)
}
func (a spoolAdapter) OpenAppend(path string) (appendHandle, error) {
	return a.inner.OpenAppend(path)
}
func (a spoolAdapter) OpenRead(path string) (readHandle, error) {
	return a.inner.OpenRead(path)
}
func (a spoolAdapter) CreateTemp(dir, pattern string) (tempHandle, error) {
	return a.inner.CreateTemp(dir, pattern)
}
func (a spoolAdapter) Rename(oldPath, newPath string) error {
	return a.inner.Rename(oldPath, newPath)
}
func (a spoolAdapter) Remove(path string) error { return a.inner.Remove(path) }
func (a spoolAdapter) ReadDir(path string) ([]string, error) {
	return a.inner.ReadDir(path)
}
func (a spoolAdapter) Stat(path string) (int64, bool, error) { return a.inner.Stat(path) }
func (a spoolAdapter) SyncDir(path string) error             { return a.inner.SyncDir(path) }

// var _ fileOps = (*faultFS)(nil) 在 spool 包内成立；此处验证同一方法集。
var _ spoolFileOps = spoolAdapter{}

func TestSpoolFSHandles(t *testing.T) {
	dir := t.TempDir()
	fs := testkit.NewSpoolFS(testkit.OSFS{})
	if err := fs.MkdirAll(filepath.Join(dir, "q"), 0o700); err != nil {
		t.Fatal(err)
	}
	q := filepath.Join(dir, "q")

	path := filepath.Join(q, "seg.log")
	h, err := fs.OpenAppend(path)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := h.Write([]byte("hello")); err != nil || n != 5 {
		t.Fatalf("Write n=%d err=%v", n, err)
	}
	if size, err := h.Size(); err != nil || size != 5 {
		t.Fatalf("Size = %d, %v", size, err)
	}
	if err := h.Truncate(3); err != nil {
		t.Fatal(err)
	}
	if size, err := h.Size(); err != nil || size != 3 {
		t.Fatalf("Truncate 后 Size = %d, %v", size, err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := fs.OpenRead(path)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 3)
	if n, err := r.ReadAt(buf, 0); err != nil || n != 3 || string(buf) != "hel" {
		t.Fatalf("ReadAt n=%d err=%v buf=%q", n, err, buf)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}

	tmp, err := fs.CreateTemp(q, ".meta-*")
	if err != nil {
		t.Fatal(err)
	}
	if tmp.Name() == "" || filepath.Dir(tmp.Name()) != q {
		t.Fatalf("临时文件名异常: %q", tmp.Name())
	}
	if _, err := tmp.Write([]byte("m")); err != nil {
		t.Fatal(err)
	}
	if err := tmp.Close(); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"c", "a", "b"} {
		if err := os.WriteFile(filepath.Join(q, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	names, err := fs.ReadDir(q)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a", "b", "c", "seg.log", filepath.Base(tmp.Name())}
	sortStrings(want)
	if len(names) != len(want) {
		t.Fatalf("ReadDir = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("ReadDir[%d] = %q, want %q", i, names[i], want[i])
		}
	}

	if size, exists, err := fs.Stat(path); err != nil || !exists || size != 3 {
		t.Fatalf("Stat = %d, %v, %v", size, exists, err)
	}
	if _, exists, err := fs.Stat(filepath.Join(q, "missing")); err != nil || exists {
		t.Fatalf("缺失文件 Stat exists=%v err=%v", exists, err)
	}
}

func TestFailNextWritePreservesW1Semantics(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "seg.log")
	fs := spoolAdapter{inner: testkit.NewSpoolFS(testkit.OSFS{})}
	fs.inner.FailNextWrite(path, 5, testkit.ErrNoSpace)

	f, err := fs.OpenAppend(path)
	if err != nil {
		t.Fatal(err)
	}
	n, err := f.Write([]byte("0123456789"))
	if n != 5 || !errors.Is(err, testkit.ErrNoSpace) {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if fs.inner.WrittenBytes() != 5 {
		t.Fatalf("WrittenBytes = %d", fs.inner.WrittenBytes())
	}
	n, err = f.Write([]byte("next"))
	if err != nil || n != 4 {
		t.Fatalf("故障后下一次写入应恢复: n=%d err=%v", n, err)
	}
	_ = f.Close()
}

func TestSpoolFSFromFaultFS(t *testing.T) {
	inner := testkit.NewFaultFS(testkit.OSFS{})
	fs := testkit.NewSpoolFSFromFaultFS(inner)
	if fs.FaultFS() != inner {
		t.Fatal("FaultFS() 未返回注入的实例")
	}
	if testkit.NewSpoolFSFromFaultFS(nil).FaultFS() == nil {
		t.Fatal("nil FaultFS 应回退到默认实例")
	}
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
