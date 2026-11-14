//go:build windows

package spool

import (
	"errors"
	"path/filepath"
	"syscall"
)

// lockQueueOS 用不共享的独占句柄取得跨进程单实例锁。句柄持有到 Close。
func lockQueueOS(dir string) (func() error, error) {
	path := filepath.Join(dir, "queue.lock")
	pathp, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(
		pathp,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, // 不共享：第二个进程打开会失败
		nil,
		syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		// ERROR_SHARING_VIOLATION(32) / ERROR_LOCK_VIOLATION(33)：已有进程
		// 独占打开锁文件。
		if errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.Errno(33)) {
			return nil, ErrQueueLocked
		}
		return nil, err
	}
	return func() error { return syscall.CloseHandle(h) }, nil
}
