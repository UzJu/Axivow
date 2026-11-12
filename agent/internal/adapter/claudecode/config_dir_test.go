package claudecode

import (
	"path/filepath"
	"testing"
)

// setCurrentUserHome 让 os.UserHomeDir 指向给定目录。Go 在 Unix 读 HOME、
// Windows 读 USERPROFILE，两处都设置才能跨平台模拟“当前用户”。
func setCurrentUserHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func TestConfigDirHonoursEnvForCurrentUser(t *testing.T) {
	home := t.TempDir()
	setCurrentUserHome(t, home)
	custom := filepath.Join(home, "custom-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", custom)
	if got := ConfigDir(home); got != custom {
		t.Fatalf("ConfigDir = %q，期望 %q", got, custom)
	}
}

func TestConfigDirIgnoresEnvForOtherUsers(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/tmp/other-user-claude")
	other := t.TempDir()
	if got := ConfigDir(other); got != filepath.Join(other, ".claude") {
		t.Fatalf("其他用户 home 不应读取当前进程环境：%q", got)
	}
}

func TestConfigDirDefaultsWithoutEnv(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	home := t.TempDir()
	if got := ConfigDir(home); got != filepath.Join(home, ".claude") {
		t.Fatalf("ConfigDir = %q，期望默认 ~/.claude", got)
	}
}

func TestConfigDirEmptyHomeUsesCurrentUser(t *testing.T) {
	home := t.TempDir()
	setCurrentUserHome(t, home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if got := ConfigDir(""); got != filepath.Join(home, ".claude") {
		t.Fatalf("ConfigDir(\"\") = %q，期望当前用户 home 下的 .claude", got)
	}
}

func TestConfigDirTrimsEnvWhitespace(t *testing.T) {
	home := t.TempDir()
	setCurrentUserHome(t, home)
	custom := filepath.Join(home, "custom-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", "  "+custom+"\n")
	if got := ConfigDir(home); got != custom {
		t.Fatalf("ConfigDir = %q，期望去除空白后的 %q", got, custom)
	}
}

func TestConfigJSONPathDefaultsToHomeRoot(t *testing.T) {
	home := t.TempDir()
	setCurrentUserHome(t, home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	want := filepath.Join(home, ".claude.json")
	if got := ConfigJSONPath(home); got != want {
		t.Fatalf("ConfigJSONPath = %q，期望默认 home 根目录 %q", got, want)
	}
}

func TestConfigJSONPathMovesWithConfigDir(t *testing.T) {
	home := t.TempDir()
	setCurrentUserHome(t, home)
	custom := filepath.Join(home, "custom-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", custom)
	want := filepath.Join(custom, ".claude.json")
	if got := ConfigJSONPath(home); got != want {
		t.Fatalf("ConfigJSONPath = %q，期望随配置目录移动 %q", got, want)
	}
}

func TestConfigJSONPathIgnoresEnvForOtherUsers(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/tmp/other-user-claude")
	other := t.TempDir()
	want := filepath.Join(other, ".claude.json")
	if got := ConfigJSONPath(other); got != want {
		t.Fatalf("其他用户 home 不应读取当前进程环境：%q", got)
	}
}
