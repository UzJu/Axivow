package openclaw

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestDescriptor(t *testing.T) {
	d := New().Descriptor()
	if d.ID != "openclaw" || d.DisplayName != "OpenClaw" {
		t.Fatalf("descriptor = %+v", d)
	}
	if d.Version == "" {
		t.Fatal("adapter 版本不能为空")
	}
}

func TestVersionComparison(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2026.10.9", "2026.10.9", 0},
		{"2026.10.10", "2026.10.9", 1},
		{"2026.9.36", "2026.10.9", -1},
		{"2026.10.10-beta.5", "2026.10.9", 1},
		{"2026.10", "2026.10.0", 0},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestVersionState(t *testing.T) {
	cases := []struct {
		version string
		want    adapter.CapabilityState
	}{
		{"", adapter.CapabilityUnknown},
		{"2026.4.14", adapter.CapabilityUnsupported},
		{"2026.4.15", adapter.CapabilitySupported},
		{"2026.9.36", adapter.CapabilityUnknown},
		{"2026.10.8", adapter.CapabilityUnknown},
		{"2026.10.9", adapter.CapabilitySupported},
		{"2026.10.10", adapter.CapabilityUnknown},
		{"2026.10.10-beta.5", adapter.CapabilityUnknown},
	}
	for _, tc := range cases {
		if got := versionState(tc.version); got != tc.want {
			t.Errorf("versionState(%q) = %q, want %q", tc.version, got, tc.want)
		}
	}
}

func TestConfigPathUnderHome(t *testing.T) {
	home := t.TempDir()
	got := ConfigPath(home)
	want := filepath.Join(home, ".openclaw", "openclaw.json")
	if got != want {
		t.Fatalf("ConfigPath = %q, want %q", got, want)
	}
}

func TestInstanceIDStablePerHome(t *testing.T) {
	home := t.TempDir()
	first := InstanceID(home)
	if first == "" || first != InstanceID(home) {
		t.Fatalf("InstanceID = %q", first)
	}
	if first == InstanceID(t.TempDir()) {
		t.Fatal("不同 home 的 InstanceID 不应相同")
	}
}

// TestResolveOpenClawBinaryFindsWindowsNPMShim 用合成 home 验证 Windows 全局
// npm 安装：守护进程 PATH 不含 %APPDATA%\npm，但 openclaw.cmd 必须仍被发现。
func TestResolveOpenClawBinaryFindsWindowsNPMShim(t *testing.T) {
	// 清空 PATH，避免宿主机真实安装抢先命中 LookPath。
	t.Setenv("PATH", "")
	home := t.TempDir()
	shim := filepath.Join(home, "AppData", "Roaming", "npm", "openclaw.cmd")
	if err := os.MkdirAll(filepath.Dir(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shim, []byte("@echo off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, reason := resolveOpenClawBinaryForOS(home, "windows")
	if path != shim || reason != "" {
		t.Fatalf("path = %q reason = %q，期望 %q", path, reason, shim)
	}
}
