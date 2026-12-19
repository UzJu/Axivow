//go:build linux

package spool

import (
	"os"

	"golang.org/x/sys/unix"
)

// dropFileCache 通过 posix_fadvise(POSIX_FADV_DONTNEED) 提示内核丢弃该文件的
// 干净页缓存（len=0 表示到文件末尾）。调用方必须先 fsync 确认数据落盘，且只在
// 不再追加的完整段关闭前或只读段完整扫描/读取结束后调用；活动段、部分读取和
// 读取出错不调用，避免追加或重试时反复从磁盘回读。这是 hint：内核忽略（如页面
// 脏或正被映射）时返回 nil，不影响正确性。
func dropFileCache(f *os.File) error {
	return unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
}

// disableFileCache 在 Linux 上无需打开时设置：由 dropFileCache 在完整段关闭或
// 读完后按段释放。
func disableFileCache(*os.File) error { return nil }
