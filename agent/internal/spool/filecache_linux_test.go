//go:build linux

package spool

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux 真实文件上 posix_fadvise(POSIX_FADV_DONTNEED) 必须成功且保留数据。
func TestDropFileCacheOnRealFileKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seg.log")
	data := bytes.Repeat([]byte("x"), 64<<10)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := dropFileCache(f); err != nil {
		t.Fatalf("dropFileCache: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("释放缓存后文件内容不一致")
	}
}

// Linux 上 dropFileCache 必须真正驱逐干净页缓存，而不只是返回 nil。
func TestDropFileCacheEvictsCleanPages(t *testing.T) {
	const size = 1 << 20
	page := os.Getpagesize()
	path := filepath.Join(t.TempDir(), "seg.log")
	var stat unix.Statfs_t
	if err := unix.Statfs(filepath.Dir(path), &stat); err == nil &&
		(stat.Type == unix.TMPFS_MAGIC || stat.Type == unix.RAMFS_MAGIC) {
		t.Skip("tmpfs/ramfs 不支持 fadvise 驱逐页缓存")
	}
	data := bytes.Repeat([]byte("x"), size)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}

	// 先通过 fd 完整读取一次，把文件页装入 page cache；随后建立未触碰页表的
	// 只读映射，用 mincore 观测驻留页数（不 fault 页，因此不影响 fadvise 驱逐）。
	buf := make([]byte, size)
	if _, err := f.ReadAt(buf, 0); err != nil {
		t.Fatal(err)
	}
	mapping, err := unix.Mmap(int(f.Fd()), 0, size, unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		t.Fatalf("Mmap: %v", err)
	}
	defer func() { _ = unix.Munmap(mapping) }()
	vec := make([]byte, (size+page-1)/page)
	residentPages := func() int {
		for i := range vec {
			vec[i] = 0
		}
		_, _, errno := syscall.Syscall6(
			syscall.SYS_MINCORE,
			uintptr(unsafe.Pointer(&mapping[0])),
			uintptr(size),
			uintptr(unsafe.Pointer(&vec[0])),
			0, 0, 0,
		)
		if errno != 0 {
			t.Fatalf("mincore: %v", errno)
		}
		n := 0
		for _, b := range vec {
			if b&1 != 0 {
				n++
			}
		}
		return n
	}

	if got := residentPages(); got == 0 {
		t.Fatal("读取后应有驻留的页缓存")
	}
	if err := dropFileCache(f); err != nil {
		t.Fatalf("dropFileCache: %v", err)
	}
	if got := residentPages(); got != 0 {
		t.Fatalf("dropFileCache 后仍有 %d 个页驻留", got)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("释放缓存后文件内容不一致")
	}
}
