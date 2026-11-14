package testkit

import (
	"errors"
	"io/fs"
	"path/filepath"
	"sync"
	"time"
)

var (
	// ErrNoSpace 模拟 ENOSPC。
	ErrNoSpace = errors.New("no space left on device")
	// ErrReadOnlyFS 模拟只读文件系统。
	ErrReadOnlyFS = errors.New("read-only file system")
	// ErrIOFailure 是通用注入 I/O 错误。
	ErrIOFailure = errors.New("injected i/o failure")
)

// ErrENOSPC 返回带 PathError 包装的 ENOSPC，贴近真实 syscall 错误形态。
func ErrENOSPC() error {
	return &fs.PathError{Op: "write", Path: "disk", Err: ErrNoSpace}
}

// Op 是 FaultFS 记录的操作类型。
type Op string

// FaultFS 支持注入的操作。
const (
	OpOpen     Op = "open"
	OpOpenFile Op = "openfile"
	OpRead     Op = "read"
	OpWrite    Op = "write"
	OpSync     Op = "sync"
	OpRename   Op = "rename"
	OpRemove   Op = "remove"
	OpMkdirAll Op = "mkdirall"
	OpStat     Op = "stat"
	OpTruncate Op = "truncate"
)

// Fault 描述一次注入。After 表示第 N 次匹配操作后触发（1 起）；0 等同 1。
// Partial 仅对写操作生效：先写入 Partial 字节，再返回 Err，模拟 torn write；
// Partial<=0 表示一个字节都不写，直接返回 Err。
// Once 为 true 时触发一次后自动移除。
type Fault struct {
	Op      Op
	Path    string // 精确路径，回退 filepath.Match 模式；空串匹配全部
	After   int
	Err     error
	Partial int
	Once    bool
}

// OpRecord 是一次已执行操作的记录。
type OpRecord struct {
	Op    Op
	Path  string
	Bytes int
	Err   error
	At    time.Time
}

// FaultFS 是一个可注入故障的 FS 包装。成功路径不会改变字节内容，只在命中
// Fault 时按 Partial 写入后返回注入错误。
type FaultFS struct {
	base FS

	mu      sync.Mutex
	faults  []Fault
	hits    map[Op]int
	records []OpRecord
	written int64
}

// NewFaultFS 包装 base 并预先注册 faults。
func NewFaultFS(base FS, faults ...Fault) *FaultFS {
	return &FaultFS{
		base:   base,
		faults: append([]Fault(nil), faults...),
		hits:   map[Op]int{},
	}
}

// Inject 追加一条故障。After<=0 归一为 1。
func (f *FaultFS) Inject(fault Fault) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fault.After <= 0 {
		fault.After = 1
	}
	f.faults = append(f.faults, fault)
}

// Records 返回操作记录快照。
func (f *FaultFS) Records() []OpRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]OpRecord(nil), f.records...)
}

// Reset 清空故障、命中计数、记录与写入字节数。
func (f *FaultFS) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults = nil
	f.hits = map[Op]int{}
	f.records = nil
	f.written = 0
}

// FailNextWrite 保留 W1 fakefs_test.go 的 failNextWrite 语义：下一次对 path 的
// Write 先写入 afterBytes 字节，再返回 err；只触发一次。afterBytes<=0 时
// 不写任何字节直接返回 err。
func (f *FaultFS) FailNextWrite(path string, afterBytes int, err error) {
	f.Inject(Fault{Op: OpWrite, Path: path, After: 1, Partial: afterBytes, Err: err, Once: true})
}

// WrittenBytes 返回成功写入的字节总数（含 torn write 的部分写入）。
func (f *FaultFS) WrittenBytes() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.written
}

// Base 返回被包装的 FS，便于测试断言。
func (f *FaultFS) Base() FS { return f.base }

// next 返回本次调用命中的故障。命中计数按 Op 全局累加。
func (f *FaultFS) next(op Op, path string) (Fault, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits[op]++
	for i := range f.faults {
		cand := f.faults[i]
		if cand.Op != op {
			continue
		}
		if cand.Path != "" && cand.Path != path {
			ok, _ := filepath.Match(cand.Path, path)
			if !ok {
				// 允许用 "*.log" 之类只匹配文件基名，避免目录分隔符使模式失效。
				ok, _ = filepath.Match(cand.Path, filepath.Base(path))
			}
			if !ok {
				continue
			}
		}
		after := cand.After
		if after <= 0 {
			after = 1
		}
		if f.hits[op] < after {
			continue
		}
		if cand.Once {
			f.faults = append(f.faults[:i], f.faults[i+1:]...)
		}
		return cand, true
	}
	return Fault{}, false
}

func (f *FaultFS) record(op Op, path string, n int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if op == OpWrite && n > 0 {
		f.written += int64(n)
	}
	f.records = append(f.records, OpRecord{Op: op, Path: path, Bytes: n, Err: err, At: time.Now()})
}

// Open 打开只读文件。
func (f *FaultFS) Open(name string) (File, error) {
	if fault, ok := f.next(OpOpen, name); ok && fault.Err != nil {
		f.record(OpOpen, name, 0, fault.Err)
		return nil, fault.Err
	}
	file, err := f.base.Open(name)
	f.record(OpOpen, name, 0, err)
	if err != nil {
		return nil, err
	}
	return &faultFile{File: file, fs: f, path: name}, nil
}

// OpenFile 按 flag/perm 打开文件。
func (f *FaultFS) OpenFile(name string, flag int, perm fs.FileMode) (File, error) {
	if fault, ok := f.next(OpOpenFile, name); ok && fault.Err != nil {
		f.record(OpOpenFile, name, 0, fault.Err)
		return nil, fault.Err
	}
	file, err := f.base.OpenFile(name, flag, perm)
	f.record(OpOpenFile, name, 0, err)
	if err != nil {
		return nil, err
	}
	return &faultFile{File: file, fs: f, path: name}, nil
}

// ReadFile 读取整个文件。
func (f *FaultFS) ReadFile(name string) ([]byte, error) {
	if fault, ok := f.next(OpRead, name); ok && fault.Err != nil {
		f.record(OpRead, name, 0, fault.Err)
		return nil, fault.Err
	}
	data, err := f.base.ReadFile(name)
	f.record(OpRead, name, len(data), err)
	return data, err
}

// WriteFile 写入整个文件。故障注入等价于“打开后写入失败”：先写 Partial
// 字节，再返回 Err。
func (f *FaultFS) WriteFile(name string, data []byte, perm fs.FileMode) error {
	if fault, ok := f.next(OpWrite, name); ok && fault.Err != nil {
		limit := partialLimit(fault.Partial, len(data))
		if limit > 0 {
			if werr := f.base.WriteFile(name, data[:limit], perm); werr != nil {
				f.record(OpWrite, name, 0, werr)
				return werr
			}
			f.record(OpWrite, name, limit, fault.Err)
			return fault.Err
		}
		f.record(OpWrite, name, 0, fault.Err)
		return fault.Err
	}
	err := f.base.WriteFile(name, data, perm)
	n := 0
	if err == nil {
		n = len(data)
	}
	f.record(OpWrite, name, n, err)
	return err
}

// Stat 返回文件信息。
func (f *FaultFS) Stat(name string) (fs.FileInfo, error) {
	if fault, ok := f.next(OpStat, name); ok && fault.Err != nil {
		f.record(OpStat, name, 0, fault.Err)
		return nil, fault.Err
	}
	info, err := f.base.Stat(name)
	f.record(OpStat, name, 0, err)
	return info, err
}

// Rename 重命名/替换文件。
func (f *FaultFS) Rename(oldpath, newpath string) error {
	if fault, ok := f.next(OpRename, oldpath); ok && fault.Err != nil {
		f.record(OpRename, oldpath, 0, fault.Err)
		return fault.Err
	}
	err := f.base.Rename(oldpath, newpath)
	f.record(OpRename, oldpath, 0, err)
	return err
}

// Remove 删除文件。
func (f *FaultFS) Remove(name string) error {
	if fault, ok := f.next(OpRemove, name); ok && fault.Err != nil {
		f.record(OpRemove, name, 0, fault.Err)
		return fault.Err
	}
	err := f.base.Remove(name)
	f.record(OpRemove, name, 0, err)
	return err
}

// MkdirAll 创建目录树。
func (f *FaultFS) MkdirAll(path string, perm fs.FileMode) error {
	if fault, ok := f.next(OpMkdirAll, path); ok && fault.Err != nil {
		f.record(OpMkdirAll, path, 0, fault.Err)
		return fault.Err
	}
	err := f.base.MkdirAll(path, perm)
	f.record(OpMkdirAll, path, 0, err)
	return err
}

// ReadDir 读取目录项。
func (f *FaultFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if fault, ok := f.next(OpRead, name); ok && fault.Err != nil {
		f.record(OpRead, name, 0, fault.Err)
		return nil, fault.Err
	}
	entries, err := f.base.ReadDir(name)
	f.record(OpRead, name, 0, err)
	return entries, err
}

// CreateTemp 在 dir 下创建临时文件。
func (f *FaultFS) CreateTemp(dir, pattern string) (File, error) {
	if fault, ok := f.next(OpOpenFile, dir); ok && fault.Err != nil {
		f.record(OpOpenFile, dir, 0, fault.Err)
		return nil, fault.Err
	}
	file, err := f.base.CreateTemp(dir, pattern)
	f.record(OpOpenFile, dir, 0, err)
	if err != nil {
		return nil, err
	}
	return &faultFile{File: file, fs: f, path: file.Name()}, nil
}

// SyncDir best-effort 同步目录。
func (f *FaultFS) SyncDir(path string) error {
	if fault, ok := f.next(OpSync, path); ok && fault.Err != nil {
		f.record(OpSync, path, 0, fault.Err)
		return fault.Err
	}
	err := f.base.SyncDir(path)
	f.record(OpSync, path, 0, err)
	return err
}

func partialLimit(partial, total int) int {
	if partial <= 0 {
		return 0
	}
	if partial > total {
		return total
	}
	return partial
}

type faultFile struct {
	File
	fs   *FaultFS
	path string
}

func (f *faultFile) Write(p []byte) (int, error) {
	fault, ok := f.fs.next(OpWrite, f.path)
	if !ok {
		n, err := f.File.Write(p)
		f.fs.record(OpWrite, f.path, n, err)
		return n, err
	}
	limit := partialLimit(fault.Partial, len(p))
	n, werr := 0, error(nil)
	if limit > 0 {
		n, werr = f.File.Write(p[:limit])
	}
	f.fs.record(OpWrite, f.path, n, fault.Err)
	if werr != nil {
		return n, werr
	}
	return n, fault.Err
}

func (f *faultFile) Sync() error {
	if fault, ok := f.fs.next(OpSync, f.path); ok && fault.Err != nil {
		f.fs.record(OpSync, f.path, 0, fault.Err)
		return fault.Err
	}
	err := f.File.Sync()
	f.fs.record(OpSync, f.path, 0, err)
	return err
}

func (f *faultFile) Truncate(size int64) error {
	if fault, ok := f.fs.next(OpTruncate, f.path); ok && fault.Err != nil {
		f.fs.record(OpTruncate, f.path, 0, fault.Err)
		return fault.Err
	}
	err := f.File.Truncate(size)
	f.fs.record(OpTruncate, f.path, 0, err)
	return err
}

// 编译期断言：FaultFS 满足 FS。
var _ FS = (*FaultFS)(nil)
