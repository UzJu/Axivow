//go:build darwin

package spool

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// macOS 追加句柄打开时必须设置 F_NOCACHE，避免 spool 写入进入统一缓冲缓存。
func TestOpenAppendDisablesFileCacheOnDarwin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seg.log")
	f, err := openAppendFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	oa, ok := f.(osAppend)
	if !ok {
		t.Fatalf("openAppendFile 返回 %T，期望 osAppend", f)
	}
	// F_NOCACHE 是 fcntl 命令号，F_GETFL 返回的是状态位 0x40000（macOS 未在
	// x/sys/unix 中导出该位名，但由内核维护并可由 F_GETFL 读回）。
	const fgetflNoCache = 0x40000
	flags, err := unix.FcntlInt(oa.Fd(), unix.F_GETFL, 0)
	if err != nil {
		t.Fatalf("F_GETFL: %v", err)
	}
	if flags&fgetflNoCache == 0 {
		t.Fatalf("追加句柄未设置 F_NOCACHE，flags=%#x", flags)
	}
	if err := dropFileCache(oa.File); err != nil {
		t.Fatalf("dropFileCache: %v", err)
	}
}
