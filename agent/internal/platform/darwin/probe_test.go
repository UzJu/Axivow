//go:build darwin

package darwin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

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
		if capability.State == platform.StateSupported && capability.Reason == "" {
			t.Errorf("%s: supported 能力必须说明实现程度或缺口", capability.Name)
		}
	}
}

func TestEnumerateProcessesSmoke(t *testing.T) {
	// 不依赖 ps 的具体输出：ps 不可用或受限时跳过，只验证最小实现可调用且不 panic。
	processes, err := New().EnumerateProcesses(context.Background())
	if err != nil {
		if platform.IsPermissionDenied(err) {
			t.Skipf("ps 权限不足，符合 permission_denied 降级路径: %v", err)
		}
		t.Skipf("ps 不可用: %v", err)
	}
	for _, process := range processes {
		if process.PID <= 0 {
			t.Errorf("解析出无效 PID: %+v", process)
		}
	}
}

func TestWatchFilesPermissionDenied(t *testing.T) {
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

	_, err := New().WatchFiles(context.Background(), platform.WatchOptions{Roots: []string{blocked}}, func(platform.FileEvent) {})
	if !errors.Is(err, platform.ErrPermissionDenied) {
		t.Fatalf("期望 permission_denied，实际 %v", err)
	}
}

func TestListSocketsSmoke(t *testing.T) {
	sockets, err := New().ListSockets(context.Background())
	if err != nil {
		if platform.IsPermissionDenied(err) {
			t.Skipf("lsof 权限不足，符合 permission_denied 降级路径: %v", err)
		}
		t.Skipf("lsof 不可用或输出无法解析: %v", err)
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

func TestParseLsof(t *testing.T) {
	out := "p100\ncnode\nn127.0.0.1:8080\nTST=LISTEN\n" +
		"p200\ncapp\nn127.0.0.1:5000->93.184.216.34:443\nTST=ESTABLISHED\n"
	sockets := parseLsof(out, "tcp")
	if len(sockets) != 2 {
		t.Fatalf("解析出 %d 个 socket，期望 2 个: %+v", len(sockets), sockets)
	}
	if sockets[0].PID != 100 || sockets[0].LocalAddr != "127.0.0.1:8080" || sockets[0].State != "LISTEN" {
		t.Errorf("第一个 socket 解析错误: %+v", sockets[0])
	}
	if sockets[1].PID != 200 || sockets[1].RemoteAddr != "93.184.216.34:443" || sockets[1].State != "ESTABLISHED" {
		t.Errorf("第二个 socket 解析错误: %+v", sockets[1])
	}
	if sockets[1].Protocol != "tcp" {
		t.Errorf("协议应为 tcp，实际 %q", sockets[1].Protocol)
	}
}
