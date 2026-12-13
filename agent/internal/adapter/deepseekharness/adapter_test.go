package deepseekharness

import (
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"testing"
)

// TestFindDSHBinaryWindowsNpmGlobal 覆盖服务 PATH 不含 %APPDATA%\npm 的情况：
// 已安装的 dsh.cmd 仍应被发现。
func TestFindDSHBinaryWindowsNpmGlobal(t *testing.T) {
	if goruntime.GOOS != "windows" {
		t.Skip("Windows npm shim 路径")
	}
	if _, err := exec.LookPath("dsh"); err == nil {
		t.Skip("本机 PATH 已有 dsh，无法隔离候选路径")
	}
	// findDSHBinary 的 home 是 OS 用户 home，%APPDATA% 也只对当前账户生效。
	// 把 USERPROFILE 指向临时 home，才能在不读写真实 profile 的前提下进入
	// sameHome 分支。
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	npmDir := filepath.Join(appData, "npm")
	if err := os.MkdirAll(npmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(npmDir, "dsh.cmd")
	if err := os.WriteFile(shim, []byte("@echo off\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, reason := findDSHBinary(home, "")
	if reason != "" {
		t.Fatalf("findDSHBinary reason = %q", reason)
	}
	// GitHub Windows runner 的临时目录经过 8.3 短名（RUNNER~1）；返回路径可能
	// 是规范化后的长名，按文件身份而不是字符串比较。
	gotInfo, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	wantInfo, err := os.Stat(shim)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(gotInfo, wantInfo) {
		t.Fatalf("findDSHBinary = %q, want %q", got, shim)
	}
}

func TestHarnessHomeHonoursDSHHomeForCurrentUser(t *testing.T) {
	override := filepath.Join(t.TempDir(), "custom-dsh")
	t.Setenv("DSH_HOME", override)
	if got := HarnessHome(""); got != override {
		t.Fatalf("HarnessHome = %q, want %q", got, override)
	}
}

func TestHarnessHomeIgnoresDSHHomeForOtherUser(t *testing.T) {
	current, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no user home")
	}
	other := filepath.Join(current, "other-user-home")
	t.Setenv("DSH_HOME", filepath.Join(current, "should-not-be-used"))
	want := filepath.Join(other, ".dsh")
	if got := HarnessHome(other); got != want {
		t.Fatalf("HarnessHome = %q, want %q", got, want)
	}
}

func TestInstanceIDSeparatesHomeAndProfile(t *testing.T) {
	a := New()
	a.Configure(Configuration{Home: filepath.Join("root", "one"), Profile: "web"})
	b := New()
	b.Configure(Configuration{Home: filepath.Join("root", "one"), Profile: "headless"})
	c := New()
	c.Configure(Configuration{Home: filepath.Join("root", "two"), Profile: "web"})

	ids := map[string]bool{}
	for _, id := range []string{a.InstanceID(""), b.InstanceID(""), c.InstanceID("")} {
		if ids[id] {
			t.Fatalf("instance ids collided: %q", id)
		}
		ids[id] = true
	}
	if a.InstanceID("") != a.InstanceID("") {
		t.Fatal("instance id must be stable")
	}
}

func TestProfileDefaultsToWeb(t *testing.T) {
	a := New()
	if got := a.Profile(); got != DefaultProfile {
		t.Fatalf("Profile = %q, want %q", got, DefaultProfile)
	}
	a.Configure(Configuration{Profile: "  custom  "})
	if got := a.Profile(); got != "custom" {
		t.Fatalf("Profile = %q, want custom", got)
	}
}

func TestValidateProfileName(t *testing.T) {
	for _, ok := range []string{"web", "headless", "sdk-minimal", "custom.profile", "a_b"} {
		if err := ValidateProfileName(ok); err != nil {
			t.Fatalf("ValidateProfileName(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", ".", "..", "../etc", "a/b", `a\b`, "a b"} {
		if err := ValidateProfileName(bad); err == nil {
			t.Fatalf("ValidateProfileName(%q) accepted", bad)
		}
	}
}

func TestDescriptorIsPreview(t *testing.T) {
	d := New().Descriptor()
	if d.ID != productID || d.DisplayName != "DeepSeek Harness" {
		t.Fatalf("descriptor = %+v", d)
	}
	if d.Lifecycle != "preview" {
		t.Fatalf("lifecycle = %q, want preview", d.Lifecycle)
	}
}
