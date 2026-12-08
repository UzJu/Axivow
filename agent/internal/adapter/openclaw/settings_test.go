package openclaw

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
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

// TestConfigGetPlainTextUnsetPath：2026.4.x 把 "Config path not found"
// 写到 stderr（runner 失败时并入返回值），没有 JSON 信封；旧版回退后安装器
// 仍应把缺失的可选路径当空值，而不是拒绝安装。
func TestConfigGetPlainTextUnsetPath(t *testing.T) {
	stubRunner(t, []byte("Config path not found: plugins.allow"), errors.New("exit status 1"))
	values, err := configGetStrings(context.Background(), "openclaw", "/home/u", "/home/u/.openclaw/openclaw.json", "plugins.allow")
	if err != nil || values != nil {
		t.Fatalf("plain-text unset path: values=%v err=%v", values, err)
	}
}

// TestConfigGetVersionConflictStaysError：配置由更新版本写入时是真实错误，
// 不能误判为“未设置”而继续改写配置。
func TestConfigGetVersionConflictStaysError(t *testing.T) {
	stubRunner(t, []byte("Config was last written by a newer OpenClaw (2026.12.3); current version is 2026.4.15."), errors.New("exit status 1"))
	if _, err := configGetStrings(context.Background(), "openclaw", "/home/u", "/home/u/.openclaw/openclaw.json", "plugins.allow"); err == nil {
		t.Fatal("version conflict must stay an error")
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
	plugins := patchPlugins(t, buildInstallPatch(nil, nil, "/opt/axivow/openclaw-plugin/axivow-security", true))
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
	plugins := patchPlugins(t, buildInstallPatch([]string{"user-plugin"}, nil, "/p", true))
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

// 2026.4.24 之前的插件 hooks schema 不认识 allowConversationAccess；从新版
// 回退后重装/修复不能写入该键，否则旧版配置校验可能失败。
func TestInstallPatchSkipsConversationAccessBeforeGate(t *testing.T) {
	plugins := patchPlugins(t, buildInstallPatch(nil, nil, "/p", false))
	entries, _ := plugins["entries"].(map[string]any)
	entry, _ := entries[AxivowPluginID].(map[string]any)
	if _, exists := entry["hooks"]; exists {
		t.Fatalf("hooks must be omitted below %s: %#v", conversationAccessMinVersion, entry)
	}
}

func TestSupportsConversationAccessByVersion(t *testing.T) {
	cases := map[string]bool{
		"":          true,
		"2026.4.15": false,
		"2026.4.23": false,
		"2026.4.24": true,
		"2026.10.9": true,
		"2026.12.3": true,
	}
	for version, want := range cases {
		if got := supportsConversationAccess(version); got != want {
			t.Fatalf("supportsConversationAccess(%q) = %v, want %v", version, got, want)
		}
	}
}

func TestLegacyPatchUnsupported(t *testing.T) {
	cases := map[string]bool{
		"openclaw config patch: exit status 1 (stderr=error: unknown option '--file' stdout=)":     true,
		"openclaw config: exit status 1 (stderr=error: unknown command 'patch' stdout=)":           true,
		"openclaw config patch: exit status 1 (stderr=Config invalid: plugins.load.paths stdout=)": false,
		"openclaw config get: exit status 1 (stderr=error: unknown command 'configx' stdout=)":     false,
	}
	for message, want := range cases {
		if got := legacyPatchUnsupported(errors.New(message), nil); got != want {
			t.Fatalf("legacyPatchUnsupported(%q) = %v, want %v", message, got, want)
		}
	}
}

// TestApplyConfigPatchFallsBackToBatchSet：2026.4.x 没有 config patch，安装
// 必须退回 batch set，且只写 Axivow 负责的 dot path。
func TestApplyConfigPatchFallsBackToBatchSet(t *testing.T) {
	var setPaths, unsetPaths []string
	old := runOpenClawCLI
	runOpenClawCLI = func(_ context.Context, _, _, _ string, args ...string) ([]byte, error) {
		if len(args) < 2 || args[0] != "config" {
			return nil, nil
		}
		switch args[1] {
		case "patch":
			return []byte("error: unknown option '--file'"), errors.New("openclaw config patch: exit status 1")
		case "set":
			raw, err := os.ReadFile(args[3])
			if err != nil {
				return nil, err
			}
			var ops []struct {
				Path string `json:"path"`
			}
			if err := json.Unmarshal(raw, &ops); err != nil {
				return nil, err
			}
			for _, op := range ops {
				setPaths = append(setPaths, op.Path)
			}
			return []byte(`{"ok":true}`), nil
		case "unset":
			unsetPaths = append(unsetPaths, args[2])
			return []byte(`{"ok":true}`), nil
		case "get":
			return []byte(`{"enabled":true}`), nil
		}
		return nil, nil
	}
	t.Cleanup(func() { runOpenClawCLI = old })

	patch := buildInstallPatch([]string{"user-plugin"}, []string{"/existing"}, "/plugin", true)
	if err := applyConfigPatch(context.Background(), "openclaw", "/h", "/h/openclaw.json", t.TempDir(), patch, true); err != nil {
		t.Fatalf("applyConfigPatch: %v", err)
	}
	want := []string{"plugins.allow", "plugins.enabled", "plugins.entries.axivow-security", "plugins.load.paths"}
	if strings.Join(setPaths, ",") != strings.Join(want, ",") {
		t.Fatalf("set paths = %v, want %v", setPaths, want)
	}
	if len(unsetPaths) != 0 {
		t.Fatalf("dry-run must not unset: %v", unsetPaths)
	}
}

// TestApplyConfigPatchFallbackUninstall：卸载 patch 的 nil 叶子走 config unset，
// 已不存在的条目视为成功。
func TestApplyConfigPatchFallbackUninstall(t *testing.T) {
	var setPaths, unsetPaths []string
	old := runOpenClawCLI
	runOpenClawCLI = func(_ context.Context, _, _, _ string, args ...string) ([]byte, error) {
		if len(args) < 2 || args[0] != "config" {
			return nil, nil
		}
		switch args[1] {
		case "patch":
			return []byte("error: unknown option '--file'"), errors.New("openclaw config patch: exit status 1")
		case "set":
			raw, err := os.ReadFile(args[3])
			if err != nil {
				return nil, err
			}
			var ops []struct {
				Path string `json:"path"`
			}
			if err := json.Unmarshal(raw, &ops); err != nil {
				return nil, err
			}
			for _, op := range ops {
				setPaths = append(setPaths, op.Path)
			}
			return []byte(`{"ok":true}`), nil
		case "get":
			return []byte(`{"enabled":true}`), nil
		case "unset":
			unsetPaths = append(unsetPaths, args[2])
			return []byte(`{"ok":true}`), nil
		}
		return nil, nil
	}
	t.Cleanup(func() { runOpenClawCLI = old })

	patch := buildUninstallPatch([]string{"user-plugin", AxivowPluginID}, []string{"/plugin"}, "/plugin")
	if err := applyConfigPatch(context.Background(), "openclaw", "/h", "/h/openclaw.json", t.TempDir(), patch, false); err != nil {
		t.Fatalf("applyConfigPatch: %v", err)
	}
	if strings.Join(setPaths, ",") != "plugins.allow,plugins.load.paths" {
		t.Fatalf("set paths = %v", setPaths)
	}
	if strings.Join(unsetPaths, ",") != "plugins.entries.axivow-security" {
		t.Fatalf("unset paths = %v", unsetPaths)
	}
}

// TestConfigGetReadsFileWithoutCLI：配置文件是严格 JSON 时直接读取，
// 不启动 2026.4.x 上单次约 6 秒的 `config get`，避免能力探测超时。
func TestConfigGetReadsFileWithoutCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "openclaw.json")
	content := `{"plugins":{"enabled":true,"allow":["axivow-security"],"load":{"paths":["/p"]},"entries":{"axivow-security":{"enabled":true}}}}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	old := runOpenClawCLI
	runOpenClawCLI = func(context.Context, string, string, string, ...string) ([]byte, error) {
		t.Fatal("严格 JSON 可读时不得调用 CLI")
		return nil, nil
	}
	t.Cleanup(func() { runOpenClawCLI = old })

	allow, err := configGetStrings(context.Background(), "openclaw", dir, path, "plugins.allow")
	if err != nil || strings.Join(allow, ",") != AxivowPluginID {
		t.Fatalf("allow = %v, err = %v", allow, err)
	}
	paths, err := configGetStrings(context.Background(), "openclaw", dir, path, "plugins.load.paths")
	if err != nil || strings.Join(paths, ",") != "/p" {
		t.Fatalf("paths = %v, err = %v", paths, err)
	}
	plugins, err := configGetObject(context.Background(), "openclaw", dir, path, "plugins")
	if err != nil || plugins == nil || plugins["enabled"] != true {
		t.Fatalf("plugins = %v, err = %v", plugins, err)
	}
	missing, err := configGetStrings(context.Background(), "openclaw", dir, path, "plugins.deny")
	if err != nil || missing != nil {
		t.Fatalf("missing path = %v, err = %v", missing, err)
	}
}
