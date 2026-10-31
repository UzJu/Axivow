//go:build linux

package linux

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const (
	maxWatches = 4096
	// inotify_event 头部：wd(4) + mask(4) + cookie(4) + len(4)。
	inotifyHeaderSize = 16
	inotifyPollDelay  = 100 * time.Millisecond
)

const inotifyMask uint32 = syscall.IN_CREATE | syscall.IN_MODIFY | syscall.IN_DELETE |
	syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO | syscall.IN_ATTRIB |
	syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF | syscall.IN_ISDIR

// WatchFiles 使用 inotify 递归观察给定根目录（受 maxWatches 限制）。inotify 或
// 内核限制导致初始化失败时降级为轮询；根目录不可读时返回 permission_denied。
// inotify 不报告触发进程，因此事件 PID 为 0；只输出 path hash/操作/时间。
func (*Probe) WatchFiles(ctx context.Context, opts platform.WatchOptions, onChange func(platform.FileEvent)) (platform.Watcher, error) {
	if onChange == nil {
		return nil, errors.New("watch: onChange 不能为空")
	}
	if len(opts.Roots) == 0 {
		return nil, errors.New("watch: 至少需要一个根目录")
	}

	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		// 容器或受限内核中 inotify 可能不可用：降级为轮询。
		return platform.StartPollingWatcher(ctx, opts, onChange)
	}

	watcher := &inotifyWatcher{
		fd:       fd,
		watches:  make(map[int32]string, 64),
		excluder: platform.NewPathExcluder(opts.Exclude...),
		onChange: onChange,
		done:     make(chan struct{}),
	}
	added, rootErr := watcher.addRoots(opts.Roots)
	if added == 0 {
		_ = syscall.Close(fd)
		if rootErr == nil {
			return nil, errors.New("watch: 没有可观察的根目录")
		}
		if platform.IsPermissionDenied(rootErr) {
			return nil, fmt.Errorf("%w: %v", platform.ErrPermissionDenied, rootErr)
		}
		return nil, rootErr
	}

	runCtx, cancel := context.WithCancel(ctx)
	watcher.cancel = cancel
	go watcher.loop(runCtx)
	return watcher, nil
}

type inotifyWatcher struct {
	fd       int
	excluder *platform.PathExcluder
	onChange func(platform.FileEvent)

	mu      sync.Mutex
	watches map[int32]string // wd → 被观察目录

	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

// Close 停止事件循环并释放 inotify fd，可安全重复调用。
func (w *inotifyWatcher) Close() error {
	w.once.Do(func() {
		w.cancel()
		<-w.done
		_ = syscall.Close(w.fd)
	})
	return nil
}

func (w *inotifyWatcher) addRoots(roots []string) (int, error) {
	added := 0
	var firstErr error
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if !info.IsDir() {
			if firstErr == nil {
				firstErr = fmt.Errorf("watch: 根路径不是目录: %s", root)
			}
			continue
		}
		if _, err := os.ReadDir(root); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if path == root {
					return walkErr
				}
				return nil
			}
			if !entry.IsDir() {
				return nil
			}
			if w.excluder.Excluded(path) {
				return fs.SkipDir
			}
			if added >= maxWatches {
				return fs.SkipAll
			}
			if err := w.addDir(path); err != nil {
				if platform.IsPermissionDenied(err) {
					return nil
				}
				return err
			}
			added++
			return nil
		})
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return added, firstErr
}

func (w *inotifyWatcher) addDir(path string) error {
	wd, err := syscall.InotifyAddWatch(w.fd, path, inotifyMask)
	if err != nil {
		return err
	}
	w.mu.Lock()
	w.watches[int32(wd)] = path
	w.mu.Unlock()
	return nil
}

func (w *inotifyWatcher) loop(ctx context.Context) {
	defer close(w.done)
	buf := make([]byte, 64*1024)
	for {
		if ctx.Err() != nil {
			return
		}
		n, err := syscall.Read(w.fd, buf)
		if n > 0 {
			w.handle(buf[:n])
		}
		if err != nil && !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EINTR) {
			return
		}
		if n <= 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(inotifyPollDelay):
			}
		}
	}
}

func (w *inotifyWatcher) handle(buf []byte) {
	for offset := 0; offset+inotifyHeaderSize <= len(buf); {
		wd := int32(binary.LittleEndian.Uint32(buf[offset:]))
		mask := binary.LittleEndian.Uint32(buf[offset+4:])
		nameLen := int(binary.LittleEndian.Uint32(buf[offset+12:]))
		offset += inotifyHeaderSize
		if nameLen < 0 || offset+nameLen > len(buf) {
			return
		}
		name := strings.TrimRight(string(buf[offset:offset+nameLen]), "\x00")
		offset += nameLen

		if mask&syscall.IN_Q_OVERFLOW != 0 {
			// 队列溢出意味着可能丢了事件；inotify 无补发能力，只能丢弃该通知。
			// 上层需要周期对账（CollectorOptions.FileReconcile）缩小缺口。
			continue
		}

		w.mu.Lock()
		dir, watched := w.watches[wd]
		w.mu.Unlock()
		if !watched {
			continue
		}
		path := dir
		if name != "" && name != "." {
			path = filepath.Join(dir, name)
		}
		if !w.excluder.Excluded(path) {
			if operation, ok := operationFor(mask); ok {
				w.onChange(platform.FileEvent{
					PathHash:   platform.HashPath(path),
					Operation:  operation,
					ObservedAt: time.Now().UTC(),
				})
				if operation == platform.FileCreate && mask&syscall.IN_ISDIR != 0 {
					// 新目录：尽力加入监听；失败时保留缺口，不中断已有观察。
					_ = w.addDir(path)
				}
			}
		}
		if mask&syscall.IN_IGNORED != 0 {
			w.mu.Lock()
			delete(w.watches, wd)
			w.mu.Unlock()
		}
	}
}

func operationFor(mask uint32) (platform.FileOperation, bool) {
	switch {
	case mask&(syscall.IN_MOVED_FROM|syscall.IN_MOVED_TO|syscall.IN_MOVE_SELF) != 0:
		return platform.FileRename, true
	case mask&syscall.IN_CREATE != 0:
		return platform.FileCreate, true
	case mask&(syscall.IN_DELETE|syscall.IN_DELETE_SELF) != 0:
		return platform.FileRemove, true
	case mask&syscall.IN_MODIFY != 0:
		return platform.FileWrite, true
	case mask&syscall.IN_ATTRIB != 0:
		return platform.FileChmod, true
	}
	return "", false
}
