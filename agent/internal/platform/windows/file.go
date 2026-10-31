//go:build windows

package windows

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const (
	fileListDirectory       = 0x0001
	fileShareAll            = 0x00000007
	openExisting            = 3
	fileFlagBackupSemantics = 0x02000000
	// FILE_NOTIFY_CHANGE_FILE_NAME | DIR_NAME | LAST_WRITE | SIZE | CREATION
	notifyFilter = 0x00000001 | 0x00000002 | 0x00000008 | 0x00000010 | 0x00000040
	notifyBuffer = 64 * 1024
)

var (
	procReadDirectoryChangesW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadDirectoryChangesW")
	procCancelIoEx            = windows.NewLazySystemDLL("kernel32.dll").NewProc("CancelIoEx")
)

type readDirWatcher struct {
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	mu      sync.Mutex
	handles []windows.Handle
}

func (w *readDirWatcher) Close() error {
	w.cancel()
	w.mu.Lock()
	for _, h := range w.handles {
		_, _, _ = procCancelIoEx.Call(uintptr(h), 0)
	}
	for _, h := range w.handles {
		_ = windows.CloseHandle(h)
	}
	w.handles = nil
	w.mu.Unlock()
	w.wg.Wait()
	return nil
}

// WatchFiles uses ReadDirectoryChangesW with subtree notifications. When no
// directory can be opened (for example a network share), it falls back to the
// cross-platform polling watcher and keeps the same bounded semantics.
func (p *Probe) WatchFiles(ctx context.Context, opts platform.WatchOptions, onChange func(platform.FileEvent)) (platform.Watcher, error) {
	if onChange == nil {
		return nil, errors.New("watch: onChange 不能为空")
	}
	if len(opts.Roots) == 0 {
		return nil, errors.New("watch: 至少需要一个根目录")
	}
	excluder := platform.NewPathExcluder(opts.Exclude...)
	runCtx, cancel := context.WithCancel(ctx)
	w := &readDirWatcher{cancel: cancel}
	started := 0
	for _, root := range opts.Roots {
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		pathPtr, err := windows.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		h, err := windows.CreateFile(pathPtr, fileListDirectory, fileShareAll, nil, openExisting, fileFlagBackupSemantics, 0)
		if err != nil {
			continue
		}
		w.mu.Lock()
		w.handles = append(w.handles, h)
		w.mu.Unlock()
		started++
		w.wg.Add(1)
		go func(root string, handle windows.Handle) {
			defer w.wg.Done()
			watchDirectory(runCtx, root, handle, excluder, onChange)
		}(root, h)
	}
	if started == 0 {
		cancel()
		return platform.StartPollingWatcher(ctx, opts, onChange)
	}
	// Abort blocking ReadDirectoryChangesW calls when the parent context ends
	// without Close being called first.
	go func() {
		<-runCtx.Done()
		w.mu.Lock()
		for _, h := range w.handles {
			_, _, _ = procCancelIoEx.Call(uintptr(h), 0)
		}
		w.mu.Unlock()
	}()
	return w, nil
}

func watchDirectory(ctx context.Context, root string, h windows.Handle, excluder *platform.PathExcluder, onChange func(platform.FileEvent)) {
	buf := make([]byte, notifyBuffer)
	for {
		if ctx.Err() != nil {
			return
		}
		var returned uint32
		r1, _, _ := procReadDirectoryChangesW.Call(
			uintptr(h),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
			1, // watch subtree
			notifyFilter,
			uintptr(unsafe.Pointer(&returned)),
			0,
			0,
		)
		if r1 == 0 {
			// The handle was closed/cancelled or the watch failed.
			return
		}
		if returned > 0 {
			processNotifications(buf[:returned], root, excluder, onChange)
		}
	}
}

func processNotifications(buf []byte, root string, excluder *platform.PathExcluder, onChange func(platform.FileEvent)) {
	offset := 0
	for {
		if offset+12 > len(buf) {
			return
		}
		next := *(*uint32)(unsafe.Pointer(&buf[offset]))
		action := *(*uint32)(unsafe.Pointer(&buf[offset+4]))
		nameLen := *(*uint32)(unsafe.Pointer(&buf[offset+8]))
		if nameLen == 0 || nameLen%2 != 0 || offset+12+int(nameLen) > len(buf) {
			return
		}
		namePtr := (*uint16)(unsafe.Pointer(&buf[offset+12]))
		name := windows.UTF16ToString(unsafe.Slice(namePtr, nameLen/2))
		if name != "" && name != "." && name != ".." {
			path := filepath.Join(root, name)
			if !excluder.Excluded(path) {
				if op, ok := notifyOperation(action); ok {
					onChange(platform.FileEvent{
						PathHash:   platform.HashPath(path),
						Operation:  op,
						ObservedAt: time.Now().UTC(),
					})
				}
			}
		}
		if next == 0 {
			return
		}
		offset += int(next)
	}
}

func notifyOperation(action uint32) (platform.FileOperation, bool) {
	switch action {
	case 1: // FILE_ACTION_ADDED
		return platform.FileCreate, true
	case 2: // FILE_ACTION_REMOVED
		return platform.FileRemove, true
	case 3: // FILE_ACTION_MODIFIED
		return platform.FileWrite, true
	case 4, 5: // FILE_ACTION_RENAMED_OLD_NAME / NEW_NAME
		return platform.FileRename, true
	default:
		return "", false
	}
}
