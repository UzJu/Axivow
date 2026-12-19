//go:build darwin

package spool

import (
	"os"

	"golang.org/x/sys/unix"
)

// disableFileCache 在打开追加句柄时设置 F_NOCACHE，让内核不再为该文件维护统一
// 缓冲缓存。macOS 没有 posix_fadvise，F_NOCACHE 是打开期设置的前向提示，不能
// 回收已有缓存页；只在写句柄设置，读句柄保留缓存以避免重复扫描时回读磁盘。
func disableFileCache(f *os.File) error {
	_, err := unix.FcntlInt(f.Fd(), unix.F_NOCACHE, 1)
	return err
}

// dropFileCache 在 macOS 上无可回收的进程归属页缓存：写句柄已禁用缓存，读句柄
// 的缓存归系统 UBC 管理且不计入服务内存上限。
func dropFileCache(*os.File) error { return nil }
