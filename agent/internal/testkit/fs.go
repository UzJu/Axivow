// Package testkit 提供 Agent 测试专用的故障注入与可控替身：
// 注入式文件系统、可推进时钟、假 exec、bufconn 假 Backend 与合成事件。
//
// 本包只允许被测试代码（*_test.go）引用，不进入 Agent 生产路径。
// 生产实现分别由 OSFS、SystemClock、OSExec 提供。
package testkit

import (
	"io"
	"io/fs"
	"os"
	"runtime"
)

// File 是 Agent 状态层实际使用的 *os.File 子集。FaultFS 返回的句柄实现该
// 接口；生产路径使用 *os.File。
type File interface {
	io.Reader
	io.Writer
	io.Closer
	io.Seeker
	io.ReaderAt
	Stat() (fs.FileInfo, error)
	Truncate(size int64) error
	Sync() error
	Name() string
}

// FS 是 os 文件操作的窄接口。测试中由 FaultFS 包装实现。
type FS interface {
	Open(name string) (File, error)
	OpenFile(name string, flag int, perm fs.FileMode) (File, error)
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, perm fs.FileMode) error
	Stat(name string) (fs.FileInfo, error)
	Rename(oldpath, newpath string) error
	Remove(name string) error
	MkdirAll(path string, perm fs.FileMode) error
	ReadDir(name string) ([]fs.DirEntry, error)
	CreateTemp(dir, pattern string) (File, error)
	SyncDir(path string) error
}

// OSFS 是生产实现，逐项委托 os。
type OSFS struct{}

// Open 打开文件用于读取。
func (OSFS) Open(name string) (File, error) { return os.Open(name) }

// OpenFile 按 flag/perm 打开文件。
func (OSFS) OpenFile(name string, flag int, perm fs.FileMode) (File, error) {
	return os.OpenFile(name, flag, perm)
}

// ReadFile 读取整个文件。
func (OSFS) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }

// WriteFile 原子性由调用方保证；这里只做普通写入。
func (OSFS) WriteFile(name string, data []byte, perm fs.FileMode) error {
	return os.WriteFile(name, data, perm)
}

// Stat 返回文件信息。
func (OSFS) Stat(name string) (fs.FileInfo, error) { return os.Stat(name) }

// Rename 重命名/替换文件。
func (OSFS) Rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

// Remove 删除文件。
func (OSFS) Remove(name string) error { return os.Remove(name) }

// MkdirAll 创建目录树。
func (OSFS) MkdirAll(path string, perm fs.FileMode) error { return os.MkdirAll(path, perm) }

// ReadDir 读取目录项。
func (OSFS) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(name) }

// CreateTemp 在 dir 下创建临时文件。
func (OSFS) CreateTemp(dir, pattern string) (File, error) { return os.CreateTemp(dir, pattern) }

// SyncDir best-effort 同步目录项。Windows 打开目录可能失败，由调用方决定
// 是否把该错误视为致命。
func (OSFS) SyncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if runtime.GOOS == "windows" {
			return nil
		}
		return err
	}
	defer f.Close()
	err = f.Sync()
	if err != nil && runtime.GOOS == "windows" {
		// Windows 不支持目录句柄 fsync。
		return nil
	}
	return err
}

// 编译期断言：*os.File 满足 File。
var _ File = (*os.File)(nil)

// 编译期断言：OSFS 满足 FS。
var _ FS = OSFS{}
