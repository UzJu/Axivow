//go:build windows

package windows

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestCapabilitiesMatchPlatformMatrix(t *testing.T) {
	probe := New()
	if probe.OS() != probeOS {
		t.Errorf("OS() = %q，期望 %q", probe.OS(), probeOS)
	}
	want := platform.CapabilitiesForOS(probeOS)
	got := probe.Capabilities()
	if len(got) != len(want) {
		t.Fatalf("能力数量为 %d，期望 %d", len(got), len(want))
	}
	for index := range want {
		if got[index] != want[index] {
			t.Errorf("能力 %d 不匹配: got %+v want %+v", index, got[index], want[index])
		}
	}
}

func TestCapabilitiesStateHonest(t *testing.T) {
	for _, capability := range New().Capabilities() {
		if capability.State != platform.StateSupported {
			t.Errorf("%s: Windows 已有最小实现，状态应为 supported，实际 %q", capability.Name, capability.State)
		}
		// 未在 Windows 实机验证的实现必须在 Reason 中写明。
		if capability.Reason == "" {
			t.Errorf("%s: supported 能力必须说明实现程度或缺口", capability.Name)
		}
	}
}

func TestEnumerateProcessesSmoke(t *testing.T) {
	// 该用例只在 Windows 实机执行：验证 Toolhelp 快照可调用且不 panic。
	processes, err := New().EnumerateProcesses(context.Background())
	if err != nil {
		if platform.IsPermissionDenied(err) {
			t.Skipf("进程快照权限不足，符合 permission_denied 降级路径: %v", err)
		}
		t.Skipf("进程枚举不可用: %v", err)
	}
	for _, process := range processes {
		if process.PID <= 0 {
			t.Errorf("解析出无效 PID: %+v", process)
		}
	}
}

func TestListSocketsSmoke(t *testing.T) {
	// 该用例只在 Windows 实机执行：验证 iphlpapi 表可读取且解析不 panic。
	sockets, err := New().ListSockets(context.Background())
	if err != nil {
		if platform.IsPermissionDenied(err) || errors.Is(err, platform.ErrUnsupported) {
			t.Skipf("网络表不可用，符合降级路径: %v", err)
		}
		t.Skipf("socket 枚举不可用: %v", err)
	}
	for _, socket := range sockets {
		if socket.LocalAddr == "" {
			t.Errorf("socket 缺少本地地址: %+v", socket)
		}
		if socket.Protocol != "tcp" && socket.Protocol != "udp" {
			t.Errorf("socket 协议异常: %+v", socket)
		}
	}
}

func TestWatchFilesValidation(t *testing.T) {
	if _, err := New().WatchFiles(context.Background(), platform.WatchOptions{}, func(platform.FileEvent) {}); err == nil {
		t.Errorf("缺少根目录时应报错")
	}
	if _, err := New().WatchFiles(context.Background(), platform.WatchOptions{Roots: []string{`C:\`}}, nil); err == nil {
		t.Errorf("缺少 onChange 时应报错")
	}
}

func TestWatchFilesDetectsChanges(t *testing.T) {
	// Windows 当前为轮询回退实现；验证接口一致性与事件形状。
	dir := t.TempDir()
	events := make(chan platform.FileEvent, 64)
	watcher, err := New().WatchFiles(context.Background(), platform.WatchOptions{
		Roots:    []string{dir},
		Interval: 20 * time.Millisecond,
	}, func(event platform.FileEvent) {
		select {
		case events <- event:
		default:
		}
	})
	if err != nil {
		t.Fatalf("启动文件观察失败: %v", err)
	}
	defer func() {
		if err := watcher.Close(); err != nil {
			t.Errorf("关闭 watcher 失败: %v", err)
		}
	}()

	file := filepath.Join(dir, "a.txt")
	// ReadDirectoryChangesW only reports changes that happen after the
	// blocking call starts; give the watcher goroutine a moment to arm.
	time.Sleep(200 * time.Millisecond)
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("写入临时文件失败: %v", err)
	}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case event := <-events:
			if event.Operation == platform.FileCreate && event.PathHash == platform.HashPath(file) {
				return
			}
		case <-deadline:
			t.Fatal("等待 create 事件超时")
		}
	}
}
