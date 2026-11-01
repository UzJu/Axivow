//go:build darwin

package darwin

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
		if process.PID != os.Getpid() {
			continue
		}
		// 自身进程必须可读：验证 UID、启动时间与命令行确实被采集。
		if process.OSUserID != strconv.Itoa(os.Getuid()) {
			t.Errorf("自身进程 UID = %q，期望 %d", process.OSUserID, os.Getuid())
		}
		if process.StartTime == nil {
			t.Errorf("自身进程缺少启动时间: %+v", process)
		}
		if process.Cmdline == "" {
			t.Errorf("自身进程缺少命令行: %+v", process)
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
	out := "p100\nu501\ncnode\nn127.0.0.1:8080\nTST=LISTEN\n" +
		"p200\nu502\ncapp\nn127.0.0.1:5000->93.184.216.34:443\nTST=ESTABLISHED\n"
	sockets := parseLsof(out, "tcp")
	if len(sockets) != 2 {
		t.Fatalf("解析出 %d 个 socket，期望 2 个: %+v", len(sockets), sockets)
	}
	if sockets[0].PID != 100 || sockets[0].OSUserID != "501" || sockets[0].LocalAddr != "127.0.0.1:8080" || sockets[0].State != "LISTEN" {
		t.Errorf("第一个 socket 解析错误: %+v", sockets[0])
	}
	if sockets[1].PID != 200 || sockets[1].OSUserID != "502" || sockets[1].RemoteAddr != "93.184.216.34:443" || sockets[1].State != "ESTABLISHED" {
		t.Errorf("第二个 socket 解析错误: %+v", sockets[1])
	}
	if sockets[1].Protocol != "tcp" {
		t.Errorf("协议应为 tcp，实际 %q", sockets[1].Protocol)
	}
}

func TestParseLsofEmptyAndMalformed(t *testing.T) {
	if sockets := parseLsof("", "tcp"); len(sockets) != 0 {
		t.Errorf("空输出应返回空列表: %+v", sockets)
	}
	if sockets := parseLsof("\n\n", "udp"); len(sockets) != 0 {
		t.Errorf("空行应被忽略: %+v", sockets)
	}
	// 只有 T 行、未知前缀、缺少 PID、空 n 行：都不应 panic，也不产生无效 socket。
	out := "TST=ESTABLISHED\nf7\ncapp\nn\npnotapid\nn127.0.0.1:9000\n"
	sockets := parseLsof(out, "tcp")
	if len(sockets) != 1 {
		t.Fatalf("期望 1 个有效 socket，实际 %+v", sockets)
	}
	if sockets[0].PID != 0 || sockets[0].LocalAddr != "127.0.0.1:9000" {
		t.Errorf("缺少 PID 时应保留 0 语义: %+v", sockets[0])
	}
}

func TestParseLsofIPv6AndListeners(t *testing.T) {
	out := "p300\ncnode\nn[::1]:8080\nTST=LISTEN\n" +
		"p400\ncapp\nn*:5353\n"
	sockets := parseLsof(out, "udp")
	if len(sockets) != 2 {
		t.Fatalf("解析出 %d 个 socket，期望 2 个: %+v", len(sockets), sockets)
	}
	if sockets[0].LocalAddr != "[::1]:8080" || sockets[0].RemoteAddr != "" || sockets[0].State != "LISTEN" {
		t.Errorf("IPv6 监听 socket 解析错误: %+v", sockets[0])
	}
	if sockets[1].LocalAddr != "*:5353" || sockets[1].RemoteAddr != "" {
		t.Errorf("通配监听 socket 解析错误: %+v", sockets[1])
	}
}

func TestSplitLsofName(t *testing.T) {
	local, remote := splitLsofName("[::1]:5000->[::2]:443")
	if local != "[::1]:5000" || remote != "[::2]:443" {
		t.Errorf("IPv6 连接拆分错误: %q %q", local, remote)
	}
	local, remote = splitLsofName(" *:8080 ")
	if local != "*:8080" || remote != "" {
		t.Errorf("监听项拆分错误: %q %q", local, remote)
	}
}

func TestParsePSOutput(t *testing.T) {
	out := "    1     0     0 Sat Nov  1 10:00:00 2026 /sbin/launchd\n" +
		"  100     1     0 Sat Nov  1 10:00:00 2026 /usr/libexec/logd\n" +
		"  200   100   501 Sat Nov  1 10:00:00 2026 app with space in name\n" +
		"garbage\n" +
		"abc 1 0 Sat Nov  1 10:00:00 2026 /bin/x\n" +
		"   0 1 0 Sat Nov  1 10:00:00 2026 /kernel\n"
	processes := parsePSOutput(out)
	if len(processes) != 3 {
		t.Fatalf("解析出 %d 个进程，期望 3 个: %+v", len(processes), processes)
	}
	if processes[0].PID != 1 || processes[0].Executable != "/sbin/launchd" || processes[0].Name != "launchd" {
		t.Errorf("launchd 解析错误: %+v", processes[0])
	}
	if processes[0].OSUserID != "0" || processes[0].StartTime == nil {
		t.Errorf("launchd 缺少 UID/启动时间: %+v", processes[0])
	}
	if processes[2].PID != 200 || processes[2].OSUserID != "501" || processes[2].Executable != "" {
		t.Errorf("含空格命令行解析错误: %+v", processes[2])
	}
	if processes[2].Name != "app" || processes[2].Cmdline != "app with space in name" {
		t.Errorf("命令行解析错误: name=%q cmdline=%q", processes[2].Name, processes[2].Cmdline)
	}
	// macOS 的 ps 输出不保留 argv 边界：必须标 not_collected，不能猜测切分。
	if !hasCoverageState(processes[2].Coverage, "argv", platform.CoverageNotCollected) {
		t.Errorf("argv 应标记 not_collected: %+v", processes[2].Coverage)
	}
	if got := parsePSOutput(""); len(got) != 0 {
		t.Errorf("空输出应返回空列表，实际 %+v", got)
	}
	if got := parsePSOutput("garbage\n1 2\n"); len(got) != 0 {
		t.Errorf("无有效行应返回空列表，实际 %+v", got)
	}
}

func hasCoverageState(items []platform.FieldCoverage, path string, state platform.CoverageState) bool {
	for _, item := range items {
		if item.Path == path && item.State == state {
			return true
		}
	}
	return false
}

func TestPSErrorPermissionSemantics(t *testing.T) {
	exitErr := &exec.ExitError{Stderr: []byte("ps: Operation not permitted")}
	if err := psError(exitErr); !platform.IsPermissionDenied(err) {
		t.Errorf("权限错误应映射为 permission_denied，实际 %v", err)
	}
	plain := errors.New("exec: ps not found")
	if err := psError(plain); err == nil || platform.IsPermissionDenied(err) {
		t.Errorf("普通错误不应映射为 permission_denied，实际 %v", err)
	}
}
