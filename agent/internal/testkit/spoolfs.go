package testkit

import (
	"io"
	"io/fs"
	"os"
	"sort"
)

// AppendHandle 是活动段追加句柄。方法集与 W1 spool.appendFile 一致。
type AppendHandle struct {
	File
}

// Write 先定位到末尾再写。不能使用 O_APPEND：Windows 上该标志只授予
// FILE_APPEND_DATA，随后 Truncate 会因缺少 FILE_WRITE_DATA 失败。
func (h *AppendHandle) Write(p []byte) (int, error) {
	if _, err := h.File.Seek(0, io.SeekEnd); err != nil {
		return 0, err
	}
	return h.File.Write(p)
}

// Size 返回当前文件长度。
func (h *AppendHandle) Size() (int64, error) {
	info, err := h.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// ReadHandle 是只读段句柄。方法集与 W1 spool.readFile 一致。
type ReadHandle struct {
	File
}

// TempHandle 是原子写临时文件。方法集与 W1 spool.tempFile 一致。
type TempHandle struct {
	File
}

// Size 返回当前文件长度。
func (h *TempHandle) Size() (int64, error) {
	info, err := h.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// SpoolFS 提供与 W1 spool.fileOps 同名的方法，但返回具体句柄类型。
//
// Go 不允许外部包实现返回未导出接口（spool.appendFile/readFile/tempFile）
// 的方法，因此 SpoolFS 不能直接满足 spool.fileOps。spool 包内的测试需持有
// 一个薄适配器，把这里的句柄赋给未导出接口：
//
//	// agent/internal/spool/fakefs_test.go（W1 所有）
//	type faultFS struct{ inner *testkit.SpoolFS }
//	func (f *faultFS) OpenAppend(p string) (appendFile, error) { return f.inner.OpenAppend(p) }
//	// ... 其余方法同理 ...
//	var _ fileOps = (*faultFS)(nil)
//
// testkit 不导入 spool，避免 import cycle；故障引擎只有 FaultFS 一套。
type SpoolFS struct {
	inner *FaultFS
}

// NewSpoolFS 用 base 构造 SpoolFS。
func NewSpoolFS(base FS) *SpoolFS {
	return &SpoolFS{inner: NewFaultFS(base)}
}

// NewSpoolFSFromFaultFS 复用已有 FaultFS（例如需要先注入故障或读取记录）。
func NewSpoolFSFromFaultFS(inner *FaultFS) *SpoolFS {
	if inner == nil {
		inner = NewFaultFS(OSFS{})
	}
	return &SpoolFS{inner: inner}
}

// FaultFS 返回底层故障引擎。
func (s *SpoolFS) FaultFS() *FaultFS { return s.inner }

// FailNextWrite 见 FaultFS.FailNextWrite。
func (s *SpoolFS) FailNextWrite(path string, afterBytes int, err error) {
	s.inner.FailNextWrite(path, afterBytes, err)
}

// Inject 见 FaultFS.Inject。
func (s *SpoolFS) Inject(fault Fault) { s.inner.Inject(fault) }

// Records 见 FaultFS.Records。
func (s *SpoolFS) Records() []OpRecord { return s.inner.Records() }

// WrittenBytes 见 FaultFS.WrittenBytes。
func (s *SpoolFS) WrittenBytes() int64 { return s.inner.WrittenBytes() }

// MkdirAll 创建目录树。
func (s *SpoolFS) MkdirAll(path string, perm fs.FileMode) error {
	return s.inner.MkdirAll(path, perm)
}

// OpenAppend 打开追加句柄。
func (s *SpoolFS) OpenAppend(path string) (*AppendHandle, error) {
	f, err := s.inner.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	handle := &AppendHandle{File: f}
	if _, err := handle.File.Seek(0, io.SeekEnd); err != nil {
		_ = f.Close()
		return nil, err
	}
	return handle, nil
}

// OpenRead 打开只读句柄。
func (s *SpoolFS) OpenRead(path string) (*ReadHandle, error) {
	f, err := s.inner.Open(path)
	if err != nil {
		return nil, err
	}
	return &ReadHandle{File: f}, nil
}

// CreateTemp 在 dir 下创建临时文件句柄。
func (s *SpoolFS) CreateTemp(dir, pattern string) (*TempHandle, error) {
	f, err := s.inner.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	return &TempHandle{File: f}, nil
}

// Rename 重命名/替换文件。
func (s *SpoolFS) Rename(oldPath, newPath string) error {
	return s.inner.Rename(oldPath, newPath)
}

// Remove 删除文件。
func (s *SpoolFS) Remove(path string) error { return s.inner.Remove(path) }

// ReadDir 返回目录内文件名，按字典序排序。
func (s *SpoolFS) ReadDir(path string) ([]string, error) {
	entries, err := s.inner.ReadDir(path)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}

// Stat 返回文件大小与是否存在。
func (s *SpoolFS) Stat(path string) (size int64, exists bool, err error) {
	info, err := s.inner.Stat(path)
	if os.IsNotExist(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return info.Size(), true, nil
}

// SyncDir best-effort 同步目录。
func (s *SpoolFS) SyncDir(path string) error { return s.inner.SyncDir(path) }

// 编译期断言：句柄提供 spool 需要的额外方法。
var (
	_ interface{ Size() (int64, error) } = (*AppendHandle)(nil)
	_ interface{ Size() (int64, error) } = (*TempHandle)(nil)
	_ interface {
		ReadAt(p []byte, off int64) (int, error)
		Close() error
	} = (*ReadHandle)(nil)
	_ io.Closer = (*AppendHandle)(nil)
	_ io.Closer = (*TempHandle)(nil)
)
