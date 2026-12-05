package openclaw

import (
	"context"
	"errors"
	"testing"
)

func stubRunner(t *testing.T, out []byte, err error) {
	t.Helper()
	old := runOpenClawCLI
	runOpenClawCLI = func(context.Context, string, string, string, ...string) ([]byte, error) {
		return out, err
	}
	t.Cleanup(func() { runOpenClawCLI = old })
}

// TestConfigGetUnsetPathYieldsEmpty：未设置的合法路径在 --json 下以退出码 1
// 和 stdout 错误信封返回，必须当作空值而不是安装失败。
func TestConfigGetUnsetPathYieldsEmpty(t *testing.T) {
	stubRunner(t, []byte(`{"error":"Config path not found: plugins.allow"}`), errors.New("exit status 1"))
	values, err := configGetStrings(context.Background(), "openclaw", "/home/u", "/home/u/.openclaw/openclaw.json", "plugins.allow")
	if err != nil {
		t.Fatalf("unset path must not fail: %v", err)
	}
	if values != nil {
		t.Fatalf("values = %v，期望 nil", values)
	}
}

// TestConfigGetUnsetObjectEnvelope：新版 CLI 使用 error.message/code。
func TestConfigGetUnsetObjectEnvelope(t *testing.T) {
	stubRunner(t, []byte(`{"error":{"code":"config_path_unset","message":"Config path not set: plugins.load.paths"}}`), errors.New("exit status 1"))
	paths, err := configGetStrings(context.Background(), "openclaw", "/home/u", "/home/u/.openclaw/openclaw.json", "plugins.load.paths")
	if err != nil || paths != nil {
		t.Fatalf("paths = %v, err = %v", paths, err)
	}
}

// TestConfigGetUsageErrorStaysError：用法错误不能被当成“未设置”。
func TestConfigGetUsageErrorStaysError(t *testing.T) {
	stubRunner(t, []byte(`{"error":{"message":"Missing required argument \"path\""}}`), errors.New("exit status 1"))
	if _, err := configGetStrings(context.Background(), "openclaw", "/home/u", "/home/u/.openclaw/openclaw.json", "plugins.allow"); err == nil {
		t.Fatal("usage error must stay an error")
	}
	stubRunner(t, []byte(`{"error":"Permission denied reading config"}`), errors.New("exit status 1"))
	if _, err := configGetStrings(context.Background(), "openclaw", "/home/u", "/home/u/.openclaw/openclaw.json", "plugins.allow"); err == nil {
		t.Fatal("permission error must stay an error")
	}
}

// TestConfigGetEmptyOutputIsUnset：部分版本对未设置路径返回空输出或 null。
func TestConfigGetEmptyOutputIsUnset(t *testing.T) {
	for _, out := range [][]byte{nil, []byte("null\n")} {
		stubRunner(t, out, nil)
		values, err := configGetStrings(context.Background(), "openclaw", "/home/u", "/home/u/.openclaw/openclaw.json", "plugins.allow")
		if err != nil || values != nil {
			t.Fatalf("out=%q values=%v err=%v", out, values, err)
		}
	}
}

// TestConfigGetObjectUnsetPath：对象读取遵循同一规则。
func TestConfigGetObjectUnsetPath(t *testing.T) {
	stubRunner(t, []byte(`{"error":"Config path not found: plugins.entries"}`), errors.New("exit status 1"))
	value, err := configGetObject(context.Background(), "openclaw", "/home/u", "/home/u/.openclaw/openclaw.json", "plugins.entries")
	if err != nil || value != nil {
		t.Fatalf("value = %v, err = %v", value, err)
	}
}

func patchPlugins(t *testing.T, patch map[string]any) map[string]any {
	t.Helper()
	plugins, ok := patch["plugins"].(map[string]any)
	if !ok {
		t.Fatalf("patch plugins = %#v", patch["plugins"])
	}
	return plugins
}

// TestInstallPatchKeepsAbsentAllowlistAbsent：没有 allow 白名单时不能只写入
// axivow-security，否则会静默禁用用户的其他插件。
func TestInstallPatchKeepsAbsentAllowlistAbsent(t *testing.T) {
	plugins := patchPlugins(t, buildInstallPatch(nil, nil, "/opt/axivow/openclaw-plugin/axivow-security"))
	if _, exists := plugins["allow"]; exists {
		t.Fatalf("absent allowlist must stay absent: %#v", plugins)
	}
	if _, exists := plugins["load"]; !exists {
		t.Fatal("load paths must be written")
	}
	if _, exists := plugins["entries"]; !exists {
		t.Fatal("plugin entry must be written")
	}
}

func TestInstallPatchExtendsExistingAllowlist(t *testing.T) {
	plugins := patchPlugins(t, buildInstallPatch([]string{"user-plugin"}, nil, "/p"))
	allow, _ := plugins["allow"].([]string)
	if len(allow) != 2 || allow[0] != "user-plugin" || allow[1] != AxivowPluginID {
		t.Fatalf("allow = %v", allow)
	}
}

func TestUninstallPatchKeepsAbsentAllowlistAbsent(t *testing.T) {
	plugins := patchPlugins(t, buildUninstallPatch(nil, []string{"/p"}, "/p"))
	if _, exists := plugins["allow"]; exists {
		t.Fatalf("absent allowlist must stay absent: %#v", plugins)
	}
}
