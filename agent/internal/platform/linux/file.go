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
	// maxFileEventsPerSecond 限制单 watcher 每秒投递的事件数。IN_ACCESS/IN_OPEN
	// 在高活跃工作区可能极高频，超限事件被丢弃并计入 coverage，不能阻塞事件循环。
	maxFileEventsPerSecond = 500
	// coverageReportInterval 限制溢出/限速 coverage 的上报频率，避免缺口本身
	// 造成事件风暴。
	coverageReportInterval = time.Second
	// watchModeName 标识本实现的观察机制。
	watchModeName = "inotify"
)

const inotifyMask uint32 = syscall.IN_CREATE | syscall.IN_MODIFY | syscall.IN_DELETE |
	syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO | syscall.IN_ATTRIB |
	syscall.IN_ACCESS | syscall.IN_OPEN |
	syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF | syscall.IN_ISDIR

// errWatchLimit 表示监听目录数已达到 maxWatches；新目录不再纳入监听，
// 由 reportWatchGap 上报覆盖缺口。
var errWatchLimit = errors.New("inotify 监听目录数达到上限")

// watchLimitExceeded 判断当前监听数是否已达上限。
func watchLimitExceeded(current, max int) bool { return current >= max }

// WatchFiles 使用 inotify 递归观察给定根目录（受 maxWatches 限制）。inotify 或
// 内核限制导致初始化失败时降级为轮询；根目录不可读时返回 permission_denied。
// inotify 不报告触发进程，因此事件 PID 为 0 并标 coverage；只输出 path hash/
// 操作/时间。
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
		fd:         fd,
		watches:    make(map[int32]string, 64),
		excluder:   platform.NewPathExcluder(opts.Exclude...),
		onChange:   onChange,
		onCoverage: opts.OnCoverage,
		done:       make(chan struct{}),
	}
	added, limited, rootErr := watcher.addRoots(opts.Roots)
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
	watcher.report(
		platform.FieldCoverage{Path: "file.pid", State: platform.CoverageNotCollected, Reason: "inotify 不报告触发进程；fanotify 需要 CAP_SYS_ADMIN，本批不启用"},
		platform.FieldCoverage{Path: "file.watch_mode", State: platform.CoverageObserved, Reason: "inotify：队列溢出与限速会产生缺口，需周期对账"},
	)
	if limited {
		watcher.report(platform.FieldCoverage{
			Path: "file.watch_limit", State: platform.CoverageNotObserved,
			Reason: fmt.Sprintf("监听目录数达到上限 %d，部分子目录未观察", maxWatches),
		})
	}

	runCtx, cancel := context.WithCancel(ctx)
	watcher.cancel = cancel
	go watcher.loop(runCtx)
	return watcher, nil
}

type inotifyWatcher struct {
	fd         int
	excluder   *platform.PathExcluder
	onChange   func(platform.FileEvent)
	onCoverage func(platform.CoverageReport)

	mu      sync.Mutex
	watches map[int32]string // wd → 被观察目录

	// 以下字段只在事件循环 goroutine 中读写，无需加锁。
	rateWindowStart time.Time
	rateCount       int
	rateDropped     uint64
	lastRateReport  time.Time
	// 新目录监听失败/达上限的节流计数，同样只在事件循环 goroutine 中访问。
	lastWatchGapReport time.Time
	watchGapCount      int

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

func (w *inotifyWatcher) addRoots(roots []string) (int, bool, error) {
	added := 0
	limited := false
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
				limited = true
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
	return added, limited, firstErr
}

// report 投递不绑定单条事件的采集缺口；回调不得阻塞。
func (w *inotifyWatcher) report(fields ...platform.FieldCoverage) {
	if w.onCoverage == nil || len(fields) == 0 {
		return
	}
	w.onCoverage(platform.CoverageReport{Subject: "file", Fields: fields})
}

// allowEvent 实施每秒事件上限。超限事件被丢弃并累计，由 reportDrops 定期上报。
func (w *inotifyWatcher) allowEvent(now time.Time) bool {
	if w.rateWindowStart.IsZero() || now.Sub(w.rateWindowStart) >= time.Second {
		w.rateWindowStart = now
		w.rateCount = 0
	}
	if w.rateCount >= maxFileEventsPerSecond {
		w.rateDropped++
		return false
	}
	w.rateCount++
	return true
}

// reportDrops 以秒级节流上报限速丢弃数量，避免缺口上报本身形成风暴。
func (w *inotifyWatcher) reportDrops(now time.Time, reason string) {
	if w.rateDropped == 0 && reason == "" {
		return
	}
	if now.Sub(w.lastRateReport) < coverageReportInterval {
		return
	}
	w.lastRateReport = now
	dropped := w.rateDropped
	w.rateDropped = 0
	message := reason
	if dropped > 0 {
		message = fmt.Sprintf("inotify 事件速率超过 %d/s，已丢弃 %d 条；%s", maxFileEventsPerSecond, dropped, reason)
	}
	w.report(platform.FieldCoverage{Path: "file.events", State: platform.CoverageNotObserved, Reason: message})
}

func (w *inotifyWatcher) addDir(path string) error {
	w.mu.Lock()
	n := len(w.watches)
	w.mu.Unlock()
	if watchLimitExceeded(n, maxWatches) {
		return errWatchLimit
	}
	wd, err := syscall.InotifyAddWatch(w.fd, path, inotifyMask)
	if err != nil {
		return err
	}
	w.mu.Lock()
	w.watches[int32(wd)] = path
	w.mu.Unlock()
	return nil
}

// reportWatchGap 按秒节流上报新目录无法监听。错误文本只保留 errno 语义，
// 不含用户目录名；计数用于说明同一窗口内漏掉多少个新目录。
func (w *inotifyWatcher) reportWatchGap(now time.Time, err error) {
	w.watchGapCount++
	if now.Sub(w.lastWatchGapReport) < coverageReportInterval {
		return
	}
	w.lastWatchGapReport = now
	count := w.watchGapCount
	w.watchGapCount = 0
	reason := "新目录未纳入监听"
	switch {
	case errors.Is(err, errWatchLimit):
		reason = fmt.Sprintf("监听目录数达到上限 %d", maxWatches)
	case errors.Is(err, syscall.ENOSPC):
		reason = "inotify watch 资源耗尽（ENOSPC）"
	case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE):
		reason = "inotify 文件描述符耗尽（EMFILE/ENFILE）"
	}
	w.report(platform.FieldCoverage{
		Path:   "file.events",
		State:  platform.CoverageNotObserved,
		Reason: fmt.Sprintf("%s：%d 个新目录未覆盖；%v", reason, count, err),
	})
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
	now := time.Now().UTC()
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
			// 队列溢出意味着可能丢了事件；inotify 无补发能力，只能记录 coverage，
			// 上层需要周期对账（CollectorOptions.FileReconcile）缩小缺口。
			w.reportDrops(now, "inotify 队列溢出，事件可能丢失")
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
			if operation, ok := operationFor(mask); ok && w.allowEvent(now) {
				w.onChange(platform.FileEvent{
					PathHash:   platform.HashPath(path),
					Operation:  operation,
					ObservedAt: now,
					WatchMode:  watchModeName,
				})
				if operation == platform.FileCreate && mask&syscall.IN_ISDIR != 0 {
					// 新目录：尽力加入监听；失败时上报覆盖缺口，不中断已有观察。
					if err := w.addDir(path); err != nil {
						w.reportWatchGap(now, err)
					}
				}
			}
		}
		if mask&syscall.IN_IGNORED != 0 {
			w.mu.Lock()
			delete(w.watches, wd)
			w.mu.Unlock()
		}
	}
	w.reportDrops(now, "")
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
	case mask&syscall.IN_ACCESS != 0:
		return platform.FileAccess, true
	case mask&syscall.IN_OPEN != 0:
		return platform.FileOpen, true
	}
	return "", false
}
