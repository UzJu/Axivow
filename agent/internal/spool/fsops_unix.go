//go:build !windows

package spool

import "os"

// openAppendFile 在 Unix 上用 O_APPEND：每次写由内核定位到末尾，且支持
// 短写后 Truncate 回滚。
func openAppendFile(path string) (appendFile, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	_ = disableFileCache(f)
	return osAppend{f}, nil
}
