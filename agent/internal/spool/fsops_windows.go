//go:build windows

package spool

import (
	"io"
	"os"
)

// openAppendFile 在 Windows 上不能用 O_APPEND：Go 会只请求
// FILE_APPEND_DATA，短写回滚所需的 Truncate 因缺少 FILE_WRITE_DATA 返回
// Access is denied。改为读写打开，每次写前显式定位到末尾。
func openAppendFile(path string) (appendFile, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		_ = f.Close()
		return nil, err
	}
	return winAppend{f}, nil
}

// winAppend 在每次写入前定位到文件末尾，模拟 O_APPEND 语义。
type winAppend struct{ *os.File }

func (f winAppend) Write(p []byte) (int, error) {
	if _, err := f.File.Seek(0, io.SeekEnd); err != nil {
		return 0, err
	}
	return f.File.Write(p)
}

func (f winAppend) Size() (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// DropCache 在 Windows 上为空操作（见 filecache_other.go）。
func (f winAppend) DropCache() error { return dropFileCache(f.File) }
