package app

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/config"
)

// 机器服务以 root/SYSTEM 运行时，能力探测必须使用真实用户 home，而不是
// 服务账号自己的 /var/root 或 systemprofile。
func TestPreferredCapabilityHomeSkipsServiceAccount(t *testing.T) {
	daemonHome := t.TempDir()
	userHome := t.TempDir()
	got := preferredCapabilityHome(daemonHome, []string{daemonHome, userHome})
	if got != userHome {
		t.Fatalf("capability home = %q，期望 %q", got, userHome)
	}
}

// 默认 /Users/* 枚举会把 macOS 系统账户（_mbsetupuser）当作候选；能力探测必须
// 选中真实用户 home，而不是该类系统账户。
func TestPreferredCapabilityHomeSkipsSetupAccount(t *testing.T) {
	root := t.TempDir()
	setup := filepath.Join(root, "_mbsetupuser")
	alice := filepath.Join(root, "alice")
	for _, dir := range []string{setup, alice} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := preferredCapabilityHome(setup, []string{setup, alice}); got != alice {
		t.Fatalf("capability home = %q，期望 %q", got, alice)
	}
}

// user_homes_glob 为空且 enumerate_user_homes 启用时，能力探测与发现使用同一个
// 平台默认 glob；探测结果必须是真实用户 home，不能是系统账户或非目录。
func TestCapabilityHomeUsesDefaultEnumerationGlob(t *testing.T) {
	enabled := true
	discovery := config.DiscoveryConfig{EnumerateUserHomes: &enabled}
	if discovery.UserHomesGlob != "" {
		t.Fatalf("前置条件：user_homes_glob 必须为空，实际 %q", discovery.UserHomesGlob)
	}
	wantGlob := config.DefaultUserHomesGlob(runtime.GOOS)
	if glob := discovery.EffectiveUserHomesGlob(runtime.GOOS); glob != wantGlob {
		t.Fatalf("空 glob + 枚举启用时 = %q，期望平台默认 %q", glob, wantGlob)
	}
	if _, err := os.UserHomeDir(); err != nil {
		t.Skipf("无法解析当前用户 home: %v", err)
	}
	a := &App{logger: slog.Default(), config: config.Config{Discovery: discovery}}
	home := a.capabilityHome()
	if home == "" {
		t.Fatal("capabilityHome 为空")
	}
	if base := filepath.Base(filepath.Clean(home)); base == "_mbsetupuser" || isPseudoUserHome(base) {
		t.Fatalf("capabilityHome 选中了系统账户 home %q", home)
	}
	info, err := os.Stat(home)
	if err != nil || !info.IsDir() {
		t.Fatalf("capabilityHome = %q 不是可读目录: %v", home, err)
	}
}

func TestEffectiveUserHomesGlob(t *testing.T) {
	enabled, disabled := true, false
	cases := []struct {
		name       string
		discovery  config.DiscoveryConfig
		wantString string
	}{
		{"explicit glob wins", config.DiscoveryConfig{UserHomesGlob: "/custom/*", EnumerateUserHomes: &disabled}, "/custom/*"},
		{"nil enumeration uses default", config.DiscoveryConfig{}, config.DefaultUserHomesGlob(runtime.GOOS)},
		{"explicit true uses default", config.DiscoveryConfig{EnumerateUserHomes: &enabled}, config.DefaultUserHomesGlob(runtime.GOOS)},
		{"explicit false disables", config.DiscoveryConfig{EnumerateUserHomes: &disabled}, ""},
	}
	for _, c := range cases {
		if got := c.discovery.EffectiveUserHomesGlob(runtime.GOOS); got != c.wantString {
			t.Fatalf("%s: glob = %q，期望 %q", c.name, got, c.wantString)
		}
	}
}

// 显式 user_homes_glob 是 discovery 与能力探测共同的有效 glob。
func TestCapabilityHomeUsesExplicitGlob(t *testing.T) {
	root := t.TempDir()
	alice := filepath.Join(root, "alice")
	bob := filepath.Join(root, "bob")
	for _, dir := range []string{alice, bob} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	disabled := false
	a := &App{logger: slog.Default(), config: config.Config{Discovery: config.DiscoveryConfig{
		UserHomesGlob:      filepath.Join(root, "*"),
		EnumerateUserHomes: &disabled,
	}}}
	if got := a.capabilityHome(); filepath.Clean(got) != alice {
		t.Fatalf("capabilityHome = %q，期望 glob 首个真实用户 home %q", got, alice)
	}
}

func TestPreferredCapabilityHomeSkipsWindowsPseudoProfiles(t *testing.T) {
	root := t.TempDir()
	public := filepath.Join(root, "Public")
	kye := filepath.Join(root, "kye")
	for _, dir := range []string{public, kye} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := preferredCapabilityHome("", []string{public, kye}); got != kye {
		t.Fatalf("capability home = %q，期望 %q", got, kye)
	}
}

func TestPreferredCapabilityHomeFallsBackToOnlyMatch(t *testing.T) {
	only := t.TempDir()
	if got := preferredCapabilityHome(only, []string{only}); got != only {
		t.Fatalf("capability home = %q，期望 %q", got, only)
	}
	if got := preferredCapabilityHome("", nil); got != "" {
		t.Fatalf("无匹配时 = %q，期望空", got)
	}
}
