package spool

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// fileOps 抽象 spool 需要的文件系统操作，便于在单元测试中注入故障
// （短写、ENOSPC、rename 失败等）。生产实现见 osFS。
type fileOps interface {
	MkdirAll(path string, perm os.FileMode) error
	OpenAppend(path string) (appendFile, error)
	OpenRead(path string) (readFile, error)
	CreateTemp(dir, pattern string) (tempFile, error)
	Rename(oldPath, newPath string) error
	Remove(path string) error
	ReadDir(path string) ([]string, error) // 仅文件名，按字典序
	Stat(path string) (size int64, exists bool, err error)
	SyncDir(path string) error
}

// appendFile 是活动段的追加句柄。Size 返回当前文件长度，用于短写回滚。
type appendFile interface {
	Write(p []byte) (int, error)
	Sync() error
	Truncate(size int64) error
	Size() (int64, error)
	Close() error
}

// readFile 是只读段句柄；ReadAt 在越过文件末尾时返回 io.EOF。
type readFile interface {
	ReadAt(p []byte, off int64) (int, error)
	Close() error
}

// tempFile 是原子写使用的临时文件。
type tempFile interface {
	appendFile
	Name() string
}

// osFS 是 fileOps 的本地文件系统实现。
type osFS struct{}

// realFS 返回真实文件系统实现。
func realFS() fileOps { return osFS{} }

func (osFS) MkdirAll(path string, perm os.FileMode) error { return os.MkdirAll(path, perm) }

func (osFS) OpenAppend(path string) (appendFile, error) {
	return openAppendFile(path)
}

func (osFS) OpenRead(path string) (readFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return osRead{f}, nil
}

func (osFS) CreateTemp(dir, pattern string) (tempFile, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	return osTemp{f}, nil
}

func (osFS) Rename(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }

func (osFS) Remove(path string) error { return os.Remove(path) }

func (osFS) ReadDir(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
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

func (osFS) Stat(path string) (int64, bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return info.Size(), true, nil
}

// SyncDir 在 Windows 上不受支持，按 best-effort 处理，失败不阻断。
func (osFS) SyncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	_ = f.Sync()
	return nil
}

// osAppend 包装 *os.File 并补充 Size。
type osAppend struct{ *os.File }

func (f osAppend) Size() (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// DropCache 在段数据 fsync 后释放其页缓存。
func (f osAppend) DropCache() error { return dropFileCache(f.File) }

// osRead 包装只读句柄并支持读完后的页缓存释放。
type osRead struct{ *os.File }

// DropCache 在读完后释放该文件页缓存。
func (f osRead) DropCache() error { return dropFileCache(f.File) }

// osTemp 包装 CreateTemp 返回的文件。
type osTemp struct{ *os.File }

func (f osTemp) Size() (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// readAllFile 通过 fileOps 读取整个文件，文件不存在时返回 os.ErrNotExist。
func readAllFile(fs fileOps, path string) ([]byte, error) {
	size, exists, err := fs.Stat(path)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, os.ErrNotExist
	}
	if size == 0 {
		return nil, nil
	}
	f, err := fs.OpenRead(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, size)
	n, err := f.ReadAt(buf, 0)
	if int64(n) < size {
		if err == nil || errors.Is(err, io.EOF) {
			return buf[:n], nil
		}
		return nil, err
	}
	return buf, nil
}

// syncDir 是 best-effort 的目录同步别名，便于调用处语义清晰。
func syncDir(fs fileOps, dir string) {
	_ = fs.SyncDir(filepath.Clean(dir))
}
