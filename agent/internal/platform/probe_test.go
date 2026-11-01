package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCapabilitiesForOSMatrix(t *testing.T) {
	cases := map[string]map[string]State{
		"darwin": {
			CapabilityProcessEnumerate: StateSupported,
			CapabilityFileWatch:        StateSupported,
			CapabilityNetworkSockets:   StateSupported,
		},
		"linux": {
			CapabilityProcessEnumerate: StateSupported,
			CapabilityFileWatch:        StateSupported,
			CapabilityNetworkSockets:   StateSupported,
		},
		"windows": {
			CapabilityProcessEnumerate: StateSupported,
			CapabilityFileWatch:        StateSupported,
			CapabilityNetworkSockets:   StateSupported,
		},
	}
	for goos, want := range cases {
		caps := CapabilitiesForOS(goos)
		if len(caps) != 3 {
			t.Fatalf("%s: 期望 3 项探针能力，实际 %d", goos, len(caps))
		}
		for _, capability := range caps {
			wantState, ok := want[capability.Name]
			if !ok {
				t.Errorf("%s: 未预期的能力名 %q", goos, capability.Name)
				continue
			}
			if capability.State != wantState {
				t.Errorf("%s/%s: 状态为 %q，期望 %q", goos, capability.Name, capability.State, wantState)
			}
			// 每项能力都必须说明实现程度或缺口，不能只给状态。
			if capability.Reason == "" {
				t.Errorf("%s/%s: 缺少 reason", goos, capability.Name)
			}
		}
	}
}

func TestWindowsCapabilitiesStateRealMachineVerification(t *testing.T) {
	for _, capability := range CapabilitiesForOS("windows") {
		if capability.State != StateSupported {
			t.Errorf("%s: Windows 已有最小实现，状态应为 supported，实际 %q", capability.Name, capability.State)
		}
		if !strings.Contains(capability.Reason, "实机验证") {
			t.Errorf("%s: Windows 能力未实机验证时 Reason 必须注明，实际 %q", capability.Name, capability.Reason)
		}
	}
}

func TestCapabilitiesForUnknownOS(t *testing.T) {
	for _, capability := range CapabilitiesForOS("plan9") {
		if capability.State != StateUnsupported {
			t.Errorf("%s: 未知平台应为 unsupported，实际 %q", capability.Name, capability.State)
		}
		if capability.Reason == "" {
			t.Errorf("%s: 未知平台缺少 reason", capability.Name)
		}
	}
}

func TestPathExcluderDefaults(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("无法确定 home 目录")
	}
	excluder := NewPathExcluder()
	excluded := []string{
		"/proc/self/status",
		"/sys/kernel",
		"/dev/null",
		"/private/var/db/anything",
		filepath.Join(home, ".ssh", "id_rsa"),
		filepath.Join(home, ".aws", "credentials"),
		filepath.Join(home, "Library", "Keychains", "login.keychain-db"),
	}
	for _, path := range excluded {
		if !excluder.Excluded(path) {
			t.Errorf("%s 应被默认排除", path)
		}
	}
	notExcluded := []string{
		filepath.Join(t.TempDir(), "workspace", "notes.txt"),
		filepath.Join(home, ".ssh2", "id_rsa"),
		"/procfs/status",
	}
	for _, path := range notExcluded {
		if excluder.Excluded(path) {
			t.Errorf("%s 不应被排除", path)
		}
	}
}

func TestPathExcluderExtraAndBoundary(t *testing.T) {
	root := t.TempDir()
	secret := filepath.Join(root, "secret")
	excluder := NewPathExcluder(secret)

	if !excluder.Excluded(secret) {
		t.Errorf("排除项自身应被排除")
	}
	if !excluder.Excluded(filepath.Join(secret, "keys", "a.pem")) {
		t.Errorf("排除项子路径应被排除")
	}
	if excluder.Excluded(secret + "-other") {
		t.Errorf("前缀相似但不是子路径的目录不应被排除")
	}
}

func TestHashPathDoesNotLeakRawPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sensitive-name.txt")
	hash := HashPath(path)
	if !strings.HasPrefix(hash, "sha256:") {
		t.Errorf("哈希应以 sha256: 为前缀，实际 %q", hash)
	}
	if strings.Contains(hash, filepath.Base(path)) {
		t.Errorf("哈希不应包含原始文件名")
	}
	if HashPath(path) != hash {
		t.Errorf("同一路径的哈希应稳定")
	}
	if HashPath(path+"2") == hash {
		t.Errorf("不同路径不应产生相同哈希")
	}
}

func TestStartPollingWatcherDetectsChanges(t *testing.T) {
	dir := t.TempDir()
	events := make(chan FileEvent, 64)
	watcher, err := StartPollingWatcher(context.Background(), WatchOptions{
		Roots:    []string{dir},
		Interval: 20 * time.Millisecond,
	}, func(event FileEvent) {
		select {
		case events <- event:
		default:
		}
	})
	if err != nil {
		t.Fatalf("启动轮询观察失败: %v", err)
	}
	defer func() {
		if err := watcher.Close(); err != nil {
			t.Errorf("关闭 watcher 失败: %v", err)
		}
	}()

	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("写入临时文件失败: %v", err)
	}
	created := waitForOperation(t, events, FileCreate)
	if created.PathHash != HashPath(file) {
		t.Errorf("create 事件的路径哈希不匹配")
	}

	if err := os.WriteFile(file, []byte("longer content"), 0o600); err != nil {
		t.Fatalf("改写临时文件失败: %v", err)
	}
	waitForOperation(t, events, FileWrite)

	if err := os.Remove(file); err != nil {
		t.Fatalf("删除临时文件失败: %v", err)
	}
	removed := waitForOperation(t, events, FileRemove)
	if removed.PathHash != HashPath(file) {
		t.Errorf("remove 事件的路径哈希不匹配")
	}
}

func waitForOperation(t *testing.T, events <-chan FileEvent, want FileOperation) FileEvent {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case event := <-events:
			if event.Operation == want {
				if event.ObservedAt.IsZero() {
					t.Errorf("%s 事件缺少时间", want)
				}
				return event
			}
		case <-deadline:
			t.Fatalf("等待 %s 事件超时", want)
		}
	}
}

func TestStartPollingWatcherMarksPollingMode(t *testing.T) {
	dir := t.TempDir()
	var reports []CoverageReport
	events := make(chan FileEvent, 16)
	watcher, err := StartPollingWatcher(context.Background(), WatchOptions{
		Roots:    []string{dir},
		Interval: 20 * time.Millisecond,
		OnCoverage: func(report CoverageReport) {
			reports = append(reports, report)
		},
	}, func(event FileEvent) {
		select {
		case events <- event:
		default:
		}
	})
	if err != nil {
		t.Fatalf("启动轮询观察失败: %v", err)
	}
	defer watcher.Close()

	if len(reports) == 0 {
		t.Fatal("轮询模式应上报 polling 缺口 coverage")
	}
	states := map[string]CoverageState{}
	for _, report := range reports {
		if report.Subject != "file" {
			t.Errorf("coverage subject = %q，期望 file", report.Subject)
		}
		for _, field := range report.Fields {
			states[field.Path] = field.State
		}
	}
	for _, path := range []string{"file.pid", "file.access", "file.open"} {
		if states[path] != CoverageNotCollected {
			t.Errorf("%s 应为 not_collected，实际 %q", path, states[path])
		}
	}
	if states["file.watch_mode"] != CoverageObserved {
		t.Errorf("file.watch_mode 应标记 observed polling，实际 %q", states["file.watch_mode"])
	}

	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("写入临时文件失败: %v", err)
	}
	created := waitForOperation(t, events, FileCreate)
	if created.WatchMode != "polling" {
		t.Errorf("轮询事件的 watch_mode = %q，期望 polling", created.WatchMode)
	}
	if created.PID != 0 {
		t.Errorf("轮询事件不应伪造 PID，实际 %d", created.PID)
	}
}

func TestStartPollingWatcherPermissionDenied(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 没有 POSIX 权限位")
	}
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限位限制")
	}
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatalf("修改目录权限失败: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o700) })

	_, err := StartPollingWatcher(context.Background(), WatchOptions{
		Roots:    []string{blocked},
		Interval: 20 * time.Millisecond,
	}, func(FileEvent) {})
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("期望 permission_denied，实际 %v", err)
	}
}

func TestWatchOptionsValidation(t *testing.T) {
	if _, err := StartPollingWatcher(context.Background(), WatchOptions{}, func(FileEvent) {}); err == nil {
		t.Errorf("缺少根目录时应报错")
	}
	if _, err := StartPollingWatcher(context.Background(), WatchOptions{Roots: []string{t.TempDir()}}, nil); err == nil {
		t.Errorf("缺少 onChange 时应报错")
	}
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("创建文件失败: %v", err)
	}
	if _, err := StartPollingWatcher(context.Background(), WatchOptions{Roots: []string{file}}, func(FileEvent) {}); err == nil {
		t.Errorf("根路径是文件时应报错")
	}
}
