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
