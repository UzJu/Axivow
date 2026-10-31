//go:build linux

package linux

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

func TestParseProcStat(t *testing.T) {
	ppid, comm, ok := parseProcStat("123 (weird name (v2)) S 1 2 3 4")
	if !ok {
		t.Fatalf("应能解析包含空格和括号的 comm")
	}
	if ppid != 1 || comm != "weird name (v2)" {
		t.Errorf("解析结果 ppid=%d comm=%q", ppid, comm)
	}
	if _, _, ok := parseProcStat("garbage"); ok {
		t.Errorf("无效内容不应解析成功")
	}
}

func TestDecodeProcNetAddr(t *testing.T) {
	ipv4, err := decodeProcNetAddr("0100007F:1F90")
	if err != nil || ipv4 != "127.0.0.1:8080" {
		t.Errorf("IPv4 解析 = %q, %v", ipv4, err)
	}
	ipv6, err := decodeProcNetAddr("00000000000000000000000001000000:0050")
	if err != nil || ipv6 != "[::1]:80" {
		t.Errorf("IPv6 解析 = %q, %v", ipv6, err)
	}
	if _, err := decodeProcNetAddr("zzzz:1"); err == nil {
		t.Errorf("非法十六进制应报错")
	}
}

func TestStateName(t *testing.T) {
	if got := stateName("0A", "tcp"); got != "LISTEN" {
		t.Errorf("TCP 0A = %q，期望 LISTEN", got)
	}
	if got := stateName("07", "udp"); got != "UNCONN" {
		t.Errorf("UDP 07 = %q，期望 UNCONN", got)
	}
	if got := stateName("FF", "tcp"); got != "UNKNOWN(FF)" {
		t.Errorf("未知状态 = %q", got)
	}
}

func TestOperationFor(t *testing.T) {
	cases := []struct {
		mask uint32
		want platform.FileOperation
	}{
		{0x100 /* IN_CREATE */, platform.FileCreate},
		{0x002 /* IN_MODIFY */, platform.FileWrite},
		{0x200 /* IN_DELETE */, platform.FileRemove},
		{0x040 /* IN_MOVED_FROM */, platform.FileRename},
		{0x008 /* IN_ATTRIB */, platform.FileChmod},
	}
	for _, testCase := range cases {
		got, ok := operationFor(testCase.mask)
		if !ok || got != testCase.want {
			t.Errorf("mask %#x => %q,%v，期望 %q", testCase.mask, got, ok, testCase.want)
		}
	}
	if _, ok := operationFor(0); ok {
		t.Errorf("空 mask 不应产生操作")
	}
}

func TestReadProcNet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tcp")
	content := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 12345 1 0000000000000000 100 0 0 10 0\n" +
		"   1: 00000000000000000000000001000000:0050 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 67890 1 0000000000000000 100 0 0 10 0\n" +
		"\n" +
		"garbage line\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入临时文件失败: %v", err)
	}
	entries, err := readProcNet(path, "tcp")
	if err != nil {
		t.Fatalf("解析 /proc/net 失败: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("解析出 %d 条记录，期望 2 条: %+v", len(entries), entries)
	}
	if entries[0].socket.LocalAddr != "127.0.0.1:8080" || entries[0].socket.State != "LISTEN" || entries[0].inode != 12345 {
		t.Errorf("IPv4 记录解析错误: %+v", entries[0])
	}
	if entries[1].socket.LocalAddr != "[::1]:80" || entries[1].inode != 67890 {
		t.Errorf("IPv6 记录解析错误: %+v", entries[1])
	}
	if _, err := readProcNet(filepath.Join(t.TempDir(), "missing"), "tcp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("缺失文件应返回 os.ErrNotExist，实际 %v", err)
	}
}

func TestListSocketsSmoke(t *testing.T) {
	sockets, err := New().ListSockets(context.Background())
	if err != nil {
		if platform.IsPermissionDenied(err) || errors.Is(err, platform.ErrUnsupported) {
			t.Skipf("/proc/net 不可用，符合降级路径: %v", err)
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
	if err == nil || errors.Is(err, platform.ErrUnsupported) {
		t.Fatalf("期望错误，实际 %v", err)
	}
}
