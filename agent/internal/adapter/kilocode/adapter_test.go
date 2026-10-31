package kilocode

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
)

func TestKiloDescriptor(t *testing.T) {
	d := New().Descriptor()
	if d.ID != "kilocode" {
		t.Fatalf("ID = %q，期望 kilocode", d.ID)
	}
	if d.DisplayName != "Kilo Code" {
		t.Fatalf("DisplayName = %q，期望 Kilo Code", d.DisplayName)
	}
	if d.Lifecycle != adapter.LifecyclePreview {
		t.Fatalf("Lifecycle = %q，期望 preview", d.Lifecycle)
	}
	if d.Version != "0.1.0" {
		t.Fatalf("Version = %q，期望 0.1.0", d.Version)
	}
}

func TestKiloInstanceIDIsHomeAndProductScoped(t *testing.T) {
	a := InstanceID("/Users/example")
	b := InstanceID("/home/example")
	if a == b {
		t.Fatalf("不同 home 应得到不同 InstanceID，均为 %q", a)
	}
	if stable := InstanceID("/Users/example"); stable != a {
		t.Fatalf("同一 home 的 InstanceID 应稳定：%q != %q", stable, a)
	}
	if !strings.HasPrefix(a, "kilocode-") {
		t.Fatalf("InstanceID = %q，应以 kilocode- 开头", a)
	}
	if a == claudecode.ClaudeInstanceID("/Users/example") {
		t.Fatal("InstanceID 不得与 Claude Code 合并")
	}
	if a == codex.CodexInstanceID("/Users/example") {
		t.Fatal("InstanceID 不得与 Codex 合并")
	}
}

func TestKiloGlobalConfigDirMatchesPluginPath(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "Users", "example")
	unixDir := filepath.Join(home, ".config", "kilo")
	for _, goos := range []string{"darwin", "linux"} {
		// macOS/Linux 必须与安装路径一致，不使用 XDG/UserConfigDir。
		got := globalConfigDir(home, goos, func() (string, error) {
			return filepath.Join(string(filepath.Separator), "xdg", "config"), nil
		})
		if got != unixDir {
			t.Fatalf("%s GlobalConfigDir = %q，期望 %q", goos, got, unixDir)
		}
	}
	winConfig := filepath.Join(string(filepath.Separator), "Users", "example", "AppData", "Roaming")
	if got := globalConfigDir(home, "windows", func() (string, error) { return winConfig, nil }); got != filepath.Join(winConfig, "kilo") {
		t.Fatalf("Windows GlobalConfigDir = %q，期望 %q", got, filepath.Join(winConfig, "kilo"))
	}
	// UserConfigDir 不可用时回退到 home/.config/kilo，避免漏扫且保持确定路径。
	if got := globalConfigDir(home, "windows", func() (string, error) { return "", os.ErrNotExist }); got != unixDir {
		t.Fatalf("Windows 回退 GlobalConfigDir = %q，期望 %q", got, unixDir)
	}
	if got := PluginPath(home, ""); got != filepath.Join(GlobalConfigDir(home), "plugin", "axivow.js") {
		t.Fatalf("PluginPath = %q，应与 GlobalConfigDir 一致", got)
	}
}

func TestKiloPaths(t *testing.T) {
	stateDir := filepath.Join(string(filepath.Separator), "var", "lib", "axivow")
	if got := ProductStatePath(stateDir); got != filepath.Join(stateDir, "kilocode-install.json") {
		t.Fatalf("ProductStatePath = %q", got)
	}
	if got := RuntimeStatePath(stateDir); got != filepath.Join(stateDir, "kilocode-runtime.json") {
		t.Fatalf("RuntimeStatePath = %q", got)
	}
	if ProductStatePath("") != "" || RuntimeStatePath("") != "" {
		t.Fatal("空状态目录应返回空路径")
	}
	if got := SettingsPath(); got != "" {
		t.Fatalf("SettingsPath = %q，不得修改 Kilo 配置", got)
	}

	home := filepath.Join(string(filepath.Separator), "Users", "example")
	override := filepath.Join(string(filepath.Separator), "opt", "kilo", "plugin")
	if got := PluginPath(home, override); got != filepath.Join(override, "axivow.js") {
		t.Fatalf("显式 plugin_dir 覆盖后 = %q", got)
	}
	got := PluginPath(home, "")
	if goruntime.GOOS == "windows" {
		if dir, err := os.UserConfigDir(); err == nil && dir != "" {
			want := filepath.Join(dir, "kilo", "plugin", "axivow.js")
			if got != want {
				t.Fatalf("Windows 默认 PluginPath = %q，期望 %q", got, want)
			}
			return
		}
	}
	want := filepath.Join(home, ".config", "kilo", "plugin", "axivow.js")
	if got != want {
		t.Fatalf("默认 PluginPath = %q，期望 %q", got, want)
	}
}
