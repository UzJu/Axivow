package testkit_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/testkit"
)

func TestFaultFSInjectsENOSPCOnNthWrite(t *testing.T) {
	dir := t.TempDir()
	ffs := testkit.NewFaultFS(testkit.OSFS{})
	ffs.Inject(testkit.Fault{Op: testkit.OpWrite, Path: "*.log", After: 2, Err: testkit.ErrENOSPC(), Once: true})

	f, err := ffs.OpenFile(filepath.Join(dir, "queue.log"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write([]byte("first")); err != nil {
		t.Fatalf("第一次写入不应失败: %v", err)
	}
	if _, err := f.Write([]byte("second")); !errors.Is(err, testkit.ErrNoSpace) {
		t.Fatalf("第二次写入应返回 ENOSPC，实际 %v", err)
	}
	if _, err := f.Write([]byte("third")); err != nil {
		t.Fatalf("Once 故障触发后应恢复: %v", err)
	}
}

func TestFaultFSPartialWriteLeavesTornRecord(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "torn.log")
	ffs := testkit.NewFaultFS(testkit.OSFS{})
	ffs.FailNextWrite(path, 5, testkit.ErrNoSpace)

	f, err := ffs.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	n, err := f.Write([]byte("0123456789"))
	if n != 5 || !errors.Is(err, testkit.ErrNoSpace) {
		t.Fatalf("torn write n=%d err=%v", n, err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 5 {
		t.Fatalf("torn write 应留下 5 字节，实际 %d", info.Size())
	}
	records := ffs.Records()
	if len(records) == 0 {
		t.Fatal("缺少操作记录")
	}
	last := records[len(records)-1]
	if last.Op != testkit.OpWrite || last.Bytes != 5 || !errors.Is(last.Err, testkit.ErrNoSpace) {
		t.Fatalf("最后一条记录 = %+v", last)
	}
	if ffs.WrittenBytes() != 5 {
		t.Fatalf("WrittenBytes = %d", ffs.WrittenBytes())
	}
}

func TestFaultFSReadOnlyOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ro.log")
	ffs := testkit.NewFaultFS(testkit.OSFS{})
	ffs.Inject(testkit.Fault{Op: testkit.OpOpenFile, Path: path, Err: testkit.ErrReadOnlyFS, Once: true})

	if _, err := ffs.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600); !errors.Is(err, testkit.ErrReadOnlyFS) {
		t.Fatalf("应返回只读错误，实际 %v", err)
	}
	if f, err := ffs.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600); err != nil {
		t.Fatalf("Once 故障触发后应恢复: %v", err)
	} else if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestFaultFSRenameFailure(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a")
	dst := filepath.Join(dir, "b")
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ffs := testkit.NewFaultFS(testkit.OSFS{})
	ffs.Inject(testkit.Fault{Op: testkit.OpRename, Err: testkit.ErrIOFailure, Once: true})

	if err := ffs.Rename(src, dst); !errors.Is(err, testkit.ErrIOFailure) {
		t.Fatalf("应返回注入的 rename 错误，实际 %v", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("rename 失败后目标文件不应存在: %v", err)
	}
	if err := ffs.Rename(src, dst); err != nil {
		t.Fatalf("恢复后 rename 应成功: %v", err)
	}
}

func TestFaultFSFaultAfterReset(t *testing.T) {
	ffs := testkit.NewFaultFS(testkit.OSFS{})
	ffs.Inject(testkit.Fault{Op: testkit.OpMkdirAll, Err: testkit.ErrIOFailure})
	ffs.Reset()
	if err := ffs.MkdirAll(filepath.Join(t.TempDir(), "ok"), 0o700); err != nil {
		t.Fatalf("Reset 后不应再注入: %v", err)
	}
}

func TestFaultFSReadDirAndStatRecords(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("1234"), 0o600); err != nil {
		t.Fatal(err)
	}
	ffs := testkit.NewFaultFS(testkit.OSFS{})
	if _, err := ffs.ReadDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := ffs.Stat(filepath.Join(dir, "f")); err != nil {
		t.Fatal(err)
	}
	ffs.Inject(testkit.Fault{Op: testkit.OpStat, Err: testkit.ErrIOFailure, Once: true})
	if _, err := ffs.Stat(filepath.Join(dir, "f")); !errors.Is(err, testkit.ErrIOFailure) {
		t.Fatalf("Stat 应注入错误，实际 %v", err)
	}
	if len(ffs.Records()) < 3 {
		t.Fatalf("操作记录不足: %+v", ffs.Records())
	}
}
