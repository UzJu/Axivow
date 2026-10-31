package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// 能力名与 Backend 能力矩阵保持一致。
const (
	CapabilityProcessEnumerate = "os:process:enumerate"
	CapabilityFileWatch        = "os:file:watch"
	CapabilityNetworkSockets   = "os:network:sockets"
)

// State 表示某项 OS 探针能力在当前平台的实现/可用状态。
type State string

const (
	// StateSupported 表示该平台存在已落地的最小实现（仍需实机验证真实系统行为）。
	StateSupported State = "supported"
	// StateUnsupported 表示该平台不存在可用的采集路径。
	StateUnsupported State = "unsupported"
	// StatePermissionDenied 表示能力存在但当前权限不足，需要降级或提权。
	StatePermissionDenied State = "permission_denied"
	// StatePlanned 表示接口与能力声明已就位，主体实现待实机完成。
	StatePlanned State = "planned"
)

// Capability 是一项 OS 探针能力的状态声明。
type Capability struct {
	Name   string `json:"name"`
	State  State  `json:"state"`
	Reason string `json:"reason,omitempty"`
}

var (
	// ErrUnsupported 表示当前平台没有该探针实现。
	ErrUnsupported = errors.New("platform probe: 当前平台未实现")
	// ErrPermissionDenied 表示探针因权限不足无法完成。
	ErrPermissionDenied = errors.New("platform probe: 权限不足")
)

// IsPermissionDenied 判断错误是否表示权限不足（包含文件系统 EACCES/EPERM）。
func IsPermissionDenied(err error) bool {
	return err != nil && (errors.Is(err, ErrPermissionDenied) || errors.Is(err, fs.ErrPermission))
}

// Process 是进程元数据。只记录标识与可执行文件路径，不读取任何文件内容。
type Process struct {
	PID        int    `json:"pid"`
	PPID       int    `json:"ppid,omitempty"`
	Name       string `json:"name,omitempty"`
	Executable string `json:"executable,omitempty"`
}

// Socket 是采样得到的网络连接/监听项。地址只记录 host:port，不记录载荷。
type Socket struct {
	Protocol   string `json:"protocol"` // tcp / udp
	LocalAddr  string `json:"local_addr"`
	RemoteAddr string `json:"remote_addr,omitempty"`
	State      string `json:"state,omitempty"`
	PID        int    `json:"pid,omitempty"`
}

// FileOperation 是文件变更的操作类型。
type FileOperation string

const (
	FileCreate FileOperation = "create"
	FileWrite  FileOperation = "write"
	FileRemove FileOperation = "remove"
	FileRename FileOperation = "rename"
	FileChmod  FileOperation = "chmod"
)

// FileEvent 是文件变更摘要。PathHash 是路径的 SHA-256，平台侧不持有原始路径，
// 更不采集文件内容；PID 为 0 表示当前实现无法提供触发进程。
type FileEvent struct {
	PathHash   string        `json:"path_hash"`
	Operation  FileOperation `json:"operation"`
	ObservedAt time.Time     `json:"observed_at"`
	PID        int           `json:"pid,omitempty"`
}

// HashPath 返回文件路径的稳定哈希，避免把原始敏感路径发送到平台。
func HashPath(path string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// WatchOptions 描述文件观察范围。Exclude 会与 DefaultExcludedPaths 合并。
type WatchOptions struct {
	Roots    []string
	Exclude  []string
	Interval time.Duration // 轮询实现使用；不设置时取默认值
}

// Watcher 是已启动的文件观察句柄。Close 必须幂等，并且在返回后不再调用
// onChange；采集编排据此保证关闭后不再向 emit 投递事件。
type Watcher interface {
	Close() error
}

// Probe 是逐 OS 探针的跨平台契约。各平台实现位于 darwin/linux/windows 子包。
type Probe interface {
	OS() string
	Capabilities() []Capability
	EnumerateProcesses(ctx context.Context) ([]Process, error)
	WatchFiles(ctx context.Context, opts WatchOptions, onChange func(FileEvent)) (Watcher, error)
	ListSockets(ctx context.Context) ([]Socket, error)
}

// DefaultExcludedPaths 是默认不观察的敏感路径前缀，避免把凭证或系统数据库路径
// 暴露给平台。`~` 在构造 PathExcluder 时展开为用户 home 目录。
//
// 已知限制：macOS 默认大小写不敏感文件系统与 Windows 用户目录无法在纯前缀表中
// 完整表达，需在实机验证时补充配置。
var DefaultExcludedPaths = []string{
	"/proc",
	"/sys",
	"/dev",
	"/private/var/db",
	"/Library/Keychains",
	"~/Library/Keychains",
	"~/.ssh",
	"~/.aws",
	"~/.azure",
	"~/.config/gcloud",
	"~/.kube",
	"~/.docker",
	"/run/secrets",
	"/var/run/secrets",
	`C:\Windows\System32\config`,
	`C:\Windows\System32\LogFiles`,
	`C:\ProgramData\Microsoft\Crypto`,
}

// PathExcluder 按规范化后的路径前缀判断是否排除。
type PathExcluder struct {
	prefixes []string
	caseFold bool
}

// NewPathExcluder 合并默认排除列表与额外排除项。
func NewPathExcluder(extra ...string) *PathExcluder {
	e := &PathExcluder{caseFold: runtime.GOOS == "windows"}
	seen := make(map[string]struct{}, len(DefaultExcludedPaths)+len(extra))
	all := make([]string, 0, len(DefaultExcludedPaths)+len(extra))
	all = append(all, DefaultExcludedPaths...)
	all = append(all, extra...)
	for _, p := range all {
		normalized := normalizeWatchPath(p)
		if normalized == "" {
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		e.prefixes = append(e.prefixes, normalized)
	}
	return e
}

// Excluded 报告 path 是否落在任一排除前缀下（含前缀本身）。
func (e *PathExcluder) Excluded(path string) bool {
	if e == nil || len(e.prefixes) == 0 {
		return false
	}
	normalized := normalizeWatchPath(path)
	if normalized == "" {
		return false
	}
	for _, prefix := range e.prefixes {
		if e.hasPrefix(normalized, prefix) {
			return true
		}
	}
	return false
}

func (e *PathExcluder) hasPrefix(path, prefix string) bool {
	if path == prefix {
		return true
	}
	if e.caseFold {
		path = strings.ToLower(path)
		prefix = strings.ToLower(prefix)
	}
	return strings.HasPrefix(path, prefix+string(filepath.Separator))
}

func normalizeWatchPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	return filepath.Clean(path)
}

// CapabilitiesForOS 返回指定 GOOS 的三项探针能力状态。darwin/linux/windows
// 均为已落地的最小实现；真实系统行为（尤其 Windows）仍需实机验证，Reason
// 中明确写出实现方式与已知缺口，不得当作低延迟审计保证。
func CapabilitiesForOS(goos string) []Capability {
	switch goos {
	case "darwin":
		return []Capability{
			{Name: CapabilityProcessEnumerate, State: StateSupported, Reason: "ps -axww 最小实现；未绑定 libproc，需实机验证"},
			{Name: CapabilityFileWatch, State: StateSupported, Reason: "轮询扫描最小实现；未接入 FSEvents，可能漏掉瞬时变更"},
			{Name: CapabilityNetworkSockets, State: StateSupported, Reason: "lsof 采样；其他用户进程可能无 PID，需实机验证"},
		}
	case "linux":
		return []Capability{
			{Name: CapabilityProcessEnumerate, State: StateSupported, Reason: "读取 /proc/<pid>/stat 与 exe 链接；不要求 root，单进程不可读时跳过"},
			{Name: CapabilityFileWatch, State: StateSupported, Reason: "inotify（不可用或队列溢出时降级/存在缺口）；不报告触发 PID"},
			{Name: CapabilityNetworkSockets, State: StateSupported, Reason: "解析 /proc/net/{tcp,tcp6,udp,udp6}；PID 需同用户 fd 可读，缺权限时精度降级"},
		}
	case "windows":
		return []Capability{
			{Name: CapabilityProcessEnumerate, State: StateSupported, Reason: "Toolhelp32Snapshot + QueryFullProcessImageName 最小实现；无权限的进程不含可执行路径，需实机验证"},
			{Name: CapabilityFileWatch, State: StateSupported, Reason: "ReadDirectoryChangesW 子树通知；目录不可打开时回退轮询；需实机验证"},
			{Name: CapabilityNetworkSockets, State: StateSupported, Reason: "GetExtendedTcpTable/GetExtendedUdpTable 采样快照；非逐连接审计，需实机验证"},
		}
	default:
		return []Capability{
			{Name: CapabilityProcessEnumerate, State: StateUnsupported, Reason: "未知平台，无进程枚举实现"},
			{Name: CapabilityFileWatch, State: StateUnsupported, Reason: "未知平台，无文件观察实现"},
			{Name: CapabilityNetworkSockets, State: StateUnsupported, Reason: "未知平台，无 socket 枚举实现"},
		}
	}
}

const (
	defaultPollInterval = 2 * time.Second
	// maxWatchFiles 限制单轮扫描文件数量，避免深目录树造成内存/IO 放大。
	maxWatchFiles = 10000
)

type fileStamp struct {
	modTime time.Time
	size    int64
}

type pollWatcher struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (w *pollWatcher) Close() error {
	w.cancel()
	<-w.done
	return nil
}

// StartPollingWatcher 是跨平台的最小文件变更观察实现：周期扫描 mtime/size 差异。
// 它是降级路径（也用于 darwin），不报告触发 PID，可能合并或漏掉两次扫描之间的
// 瞬时变更。只输出路径哈希、操作与时间，不读取文件内容。
func StartPollingWatcher(ctx context.Context, opts WatchOptions, onChange func(FileEvent)) (Watcher, error) {
	if onChange == nil {
		return nil, errors.New("watch: onChange 不能为空")
	}
	if len(opts.Roots) == 0 {
		return nil, errors.New("watch: 至少需要一个根目录")
	}
	excluder := NewPathExcluder(opts.Exclude...)
	roots := make([]string, 0, len(opts.Roots))
	var permErr, firstErr error
	for _, root := range opts.Roots {
		info, err := os.Stat(root)
		if err != nil {
			if IsPermissionDenied(err) {
				permErr = err
			} else if firstErr == nil {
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
			if IsPermissionDenied(err) {
				permErr = err
			} else if firstErr == nil {
				firstErr = err
			}
			continue
		}
		roots = append(roots, root)
	}
	if len(roots) == 0 {
		if permErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrPermissionDenied, permErr)
		}
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, errors.New("watch: 没有可观察的根目录")
	}
	previous, err := scanTree(roots, excluder)
	if err != nil {
		return nil, err
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = defaultPollInterval
	}
	runCtx, cancel := context.WithCancel(ctx)
	watcher := &pollWatcher{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(watcher.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				current, err := scanTree(roots, excluder)
				if err != nil {
					// 本轮不可读：保留上一轮快照，避免误报整树删除。
					continue
				}
				emitChanges(previous, current, onChange)
				previous = current
			}
		}
	}()
	return watcher, nil
}

func scanTree(roots []string, excluder *PathExcluder) (map[string]fileStamp, error) {
	snapshot := make(map[string]fileStamp, 256)
	var firstErr error
	for _, root := range roots {
		rootEntries := make(map[string]fileStamp, 64)
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if path == root {
					return walkErr // 根不可读：整轮放弃，保留旧快照
				}
				return nil // 子树不可读：跳过
			}
			if excluder.Excluded(path) {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			if len(snapshot)+len(rootEntries) >= maxWatchFiles {
				return fs.SkipAll
			}
			info, err := entry.Info()
			if err != nil {
				return nil
			}
			rootEntries[path] = fileStamp{modTime: info.ModTime(), size: info.Size()}
			return nil
		})
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for path, stamp := range rootEntries {
			snapshot[path] = stamp
		}
	}
	// 任一根目录本轮不可读就放弃整轮，避免把部分快照差异误报为删除。
	if firstErr != nil {
		return nil, firstErr
	}
	return snapshot, nil
}

func emitChanges(previous, current map[string]fileStamp, onChange func(FileEvent)) {
	paths := make([]string, 0, len(previous)+len(current))
	seen := make(map[string]struct{}, len(previous)+len(current))
	for path := range previous {
		seen[path] = struct{}{}
		paths = append(paths, path)
	}
	for path := range current {
		if _, ok := seen[path]; ok {
			continue
		}
		paths = append(paths, path)
	}
	sort.Strings(paths)
	now := time.Now().UTC()
	for _, path := range paths {
		oldStamp, hadOld := previous[path]
		newStamp, hasNew := current[path]
		switch {
		case !hadOld && hasNew:
			onChange(FileEvent{PathHash: HashPath(path), Operation: FileCreate, ObservedAt: now})
		case hadOld && !hasNew:
			onChange(FileEvent{PathHash: HashPath(path), Operation: FileRemove, ObservedAt: now})
		case hadOld && hasNew && (!oldStamp.modTime.Equal(newStamp.modTime) || oldStamp.size != newStamp.size):
			onChange(FileEvent{PathHash: HashPath(path), Operation: FileWrite, ObservedAt: now})
		}
	}
}
