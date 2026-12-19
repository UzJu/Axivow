package spool

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"testing"
)

// fault 描述一次注入的写入故障。
type fault struct {
	afterBytes int
	err        error
}

// readFault 描述一次注入的读取故障；skip>0 时先正常读取 skip 次再返回错误。
type readFault struct {
	skip int
	err  error
}

// faultFS 是内存文件系统，用于注入短写、ENOSPC 等故障。
type faultFS struct {
	mu         sync.Mutex
	data       map[string][]byte
	dirs       map[string]bool
	faults     map[string][]fault
	syncFaults map[string][]error
	dropFaults map[string][]error
	readFaults map[string][]readFault
	removeOnce map[string]error
	renameErr  error
	written    int64
	temps      int
	statCallsN int
	cacheOps   []string
}

func newFaultFS() *faultFS {
	return &faultFS{
		data:       map[string][]byte{},
		dirs:       map[string]bool{},
		faults:     map[string][]fault{},
		syncFaults: map[string][]error{},
		dropFaults: map[string][]error{},
		readFaults: map[string][]readFault{},
		removeOnce: map[string]error{},
	}
}

func (f *faultFS) failNextWrite(path string, afterBytes int, err error) {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults[path] = append(f.faults[path], fault{afterBytes: afterBytes, err: err})
}

func (f *faultFS) failNextSync(path string, err error) {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.syncFaults[path] = append(f.syncFaults[path], err)
}

func (f *faultFS) failNextDrop(path string, err error) {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropFaults[path] = append(f.dropFaults[path], err)
}

func (f *faultFS) failNextRead(path string, err error) {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.readFaults[path] = append(f.readFaults[path], readFault{err: err})
}

func (f *faultFS) failReadAfter(path string, skips int, err error) {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.readFaults[path] = append(f.readFaults[path], readFault{skip: skips, err: err})
}

func (f *faultFS) cacheLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.cacheOps...)
}

func (f *faultFS) clearCacheLog() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cacheOps = nil
}

func (f *faultFS) failNextRemove(path string, err error) {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removeOnce[path] = err
}

func (f *faultFS) failNextRename(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renameErr = err
}

func (f *faultFS) writtenBytes() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.written
}

func (f *faultFS) statCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.statCallsN
}

func (f *faultFS) WriteFileForTest(path string, data []byte) error {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data[path] = append([]byte(nil), data...)
	return nil
}

func (f *faultFS) RawForTest(path string) []byte {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.data[path]...)
}

func (f *faultFS) MkdirAll(path string, _ os.FileMode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	// 虚拟路径在两平台都必须归一化为同一套键；Windows 的 filepath.Dir
	// 对根路径返回自身，不能再用 Unix 的 "/" 作为终止条件。
	for p := filepath.Clean(path); ; {
		f.dirs[p] = true
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	return nil
}

func (f *faultFS) OpenAppend(path string) (appendFile, error) {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.dirs[filepath.Dir(path)] {
		return nil, os.ErrNotExist
	}
	return &faultAppend{fs: f, path: path}, nil
}

func (f *faultFS) OpenRead(path string) (readFile, error) {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.data[path]; !ok {
		return nil, os.ErrNotExist
	}
	return &faultRead{fs: f, path: path}, nil
}

func (f *faultFS) CreateTemp(dir, pattern string) (tempFile, error) {
	dir = filepath.Clean(dir)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.dirs[dir] {
		return nil, os.ErrNotExist
	}
	f.temps++
	name := filepath.Join(dir, fmt.Sprintf(".tmp-%d-%s", f.temps, pattern))
	return &faultTemp{faultAppend{fs: f, path: name}, name}, nil
}

func (f *faultFS) Rename(oldPath, newPath string) error {
	oldPath = filepath.Clean(oldPath)
	newPath = filepath.Clean(newPath)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.renameErr != nil {
		err := f.renameErr
		f.renameErr = nil
		return err
	}
	data, ok := f.data[oldPath]
	if !ok {
		return os.ErrNotExist
	}
	f.data[newPath] = data
	delete(f.data, oldPath)
	return nil
}

func (f *faultFS) Remove(path string) error {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	if err, ok := f.removeOnce[path]; ok {
		delete(f.removeOnce, path)
		return err
	}
	if _, ok := f.data[path]; !ok {
		return os.ErrNotExist
	}
	delete(f.data, path)
	return nil
}

func (f *faultFS) ReadDir(path string) ([]string, error) {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.dirs[path] {
		return nil, os.ErrNotExist
	}
	var names []string
	for p := range f.data {
		if filepath.Dir(p) == path {
			names = append(names, filepath.Base(p))
		}
	}
	sort.Strings(names)
	return names, nil
}

func (f *faultFS) Stat(path string) (int64, bool, error) {
	path = filepath.Clean(path)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statCallsN++
	if data, ok := f.data[path]; ok {
		return int64(len(data)), true, nil
	}
	if f.dirs[path] {
		return 0, true, nil
	}
	return 0, false, nil
}

func (f *faultFS) SyncDir(string) error { return nil }

type faultAppend struct {
	fs   *faultFS
	path string
}

func (a *faultAppend) Write(p []byte) (int, error) {
	a.fs.mu.Lock()
	defer a.fs.mu.Unlock()
	if q := a.fs.faults[a.path]; len(q) > 0 {
		ft := q[0]
		a.fs.faults[a.path] = q[1:]
		if ft.afterBytes > len(p) {
			ft.afterBytes = len(p)
		}
		a.fs.data[a.path] = append(a.fs.data[a.path], p[:ft.afterBytes]...)
		a.fs.written += int64(ft.afterBytes)
		return ft.afterBytes, ft.err
	}
	a.fs.data[a.path] = append(a.fs.data[a.path], p...)
	a.fs.written += int64(len(p))
	return len(p), nil
}

func (a *faultAppend) Sync() error {
	a.fs.mu.Lock()
	defer a.fs.mu.Unlock()
	if q := a.fs.syncFaults[a.path]; len(q) > 0 {
		err := q[0]
		a.fs.syncFaults[a.path] = q[1:]
		return err
	}
	a.fs.cacheOps = append(a.fs.cacheOps, "sync:"+a.path)
	return nil
}

func (a *faultAppend) DropCache() error {
	a.fs.mu.Lock()
	defer a.fs.mu.Unlock()
	a.fs.cacheOps = append(a.fs.cacheOps, "drop:"+a.path)
	if q := a.fs.dropFaults[a.path]; len(q) > 0 {
		err := q[0]
		a.fs.dropFaults[a.path] = q[1:]
		return err
	}
	return nil
}

func (a *faultAppend) Truncate(size int64) error {
	a.fs.mu.Lock()
	defer a.fs.mu.Unlock()
	d := a.fs.data[a.path]
	if size < int64(len(d)) {
		a.fs.data[a.path] = d[:size]
	}
	return nil
}

func (a *faultAppend) Size() (int64, error) {
	a.fs.mu.Lock()
	defer a.fs.mu.Unlock()
	return int64(len(a.fs.data[a.path])), nil
}

func (a *faultAppend) Close() error {
	a.fs.mu.Lock()
	defer a.fs.mu.Unlock()
	a.fs.cacheOps = append(a.fs.cacheOps, "close:"+a.path)
	return nil
}

type faultTemp struct {
	faultAppend
	name string
}

func (t *faultTemp) Name() string { return t.name }

type faultRead struct {
	fs   *faultFS
	path string
}

func (r *faultRead) ReadAt(p []byte, off int64) (int, error) {
	r.fs.mu.Lock()
	defer r.fs.mu.Unlock()
	if q := r.fs.readFaults[r.path]; len(q) > 0 {
		if q[0].skip > 0 {
			q[0].skip--
			r.fs.readFaults[r.path] = q
		} else {
			err := q[0].err
			r.fs.readFaults[r.path] = q[1:]
			return 0, err
		}
	}
	d := r.fs.data[r.path]
	if off >= int64(len(d)) {
		return 0, io.EOF
	}
	n := copy(p, d[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (r *faultRead) Close() error {
	r.fs.mu.Lock()
	defer r.fs.mu.Unlock()
	r.fs.cacheOps = append(r.fs.cacheOps, "close:"+r.path)
	return nil
}

func (r *faultRead) DropCache() error {
	r.fs.mu.Lock()
	defer r.fs.mu.Unlock()
	r.fs.cacheOps = append(r.fs.cacheOps, "drop:"+r.path)
	if q := r.fs.dropFaults[r.path]; len(q) > 0 {
		err := q[0]
		r.fs.dropFaults[r.path] = q[1:]
		return err
	}
	return nil
}

func TestFaultFSInjectsShortWrite(t *testing.T) {
	fs := newFaultFS()
	if err := fs.MkdirAll("/q", 0o700); err != nil {
		t.Fatal(err)
	}
	fs.failNextWrite("/q/a.log", 5, syscall.ENOSPC)
	f, err := fs.OpenAppend("/q/a.log")
	if err != nil {
		t.Fatal(err)
	}
	n, err := f.Write([]byte("0123456789"))
	if n != 5 || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if size, ok, _ := fs.Stat("/q/a.log"); !ok || size != 5 {
		t.Fatalf("部分写入应保留 5 字节，实际 %d", size)
	}
}
