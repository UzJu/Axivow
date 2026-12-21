package openclaw

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

type fakeCLI struct {
	allow     []string
	loadPaths []string
	failDry   bool
	patches   []map[string]any
}

func (f *fakeCLI) run(_ context.Context, _, _, _ string, args ...string) ([]byte, error) {
	switch {
	case len(args) >= 4 && args[0] == "config" && args[1] == "get" && args[2] == "plugins.allow":
		return json.Marshal(f.allow)
	case len(args) >= 4 && args[0] == "config" && args[1] == "get" && args[2] == "plugins.load.paths":
		return json.Marshal(f.loadPaths)
	case len(args) >= 4 && args[0] == "config" && args[1] == "patch":
		path := ""
		dryRun := false
		for i := 0; i < len(args); i++ {
			if args[i] == "--file" && i+1 < len(args) {
				path = args[i+1]
			}
			if args[i] == "--dry-run" {
				dryRun = true
			}
		}
		if path == "" {
			return nil, errors.New("missing patch file")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var patch map[string]any
		if err := json.Unmarshal(data, &patch); err != nil {
			return nil, err
		}
		if dryRun {
			if f.failDry {
				return nil, errors.New("dry run rejected")
			}
			return []byte(`{"ok":true}`), nil
		}
		f.patches = append(f.patches, patch)
		return []byte(`{"ok":true}`), nil
	}
	return nil, errors.New("unexpected args: " + strings.Join(args, " "))
}

func installFixture(t *testing.T, fake *fakeCLI) (InstallConfig, string, string) {
	t.Helper()
	home := t.TempDir()
	settings := filepath.Join(home, ".openclaw", "openclaw.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	// JSON5 形态（注释、无引号键、单引号）现在由本地只读解析器直接读取，
	// 不需要为读取 allow/load.paths 启动 CLI；fake runner 只负责记录配置
	// patch 调用。内容与 fake 的既有 allow/loadPaths 语义保持一致。
	initial := `{
  // OpenClaw 默认配置可能使用 JSON5。
  plugins: {
    allow: ['other'],
    load: { paths: ['/old/plugins'] },
  },
}
`
	if err := os.WriteFile(settings, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state", "openclaw-integration.json")
	cfg := InstallConfig{
		Home:               home,
		ExePath:            "/fake/bin/axivow-agent",
		AxivowConfigPath:   "/fake/agent.yaml",
		SettingsPath:       settings,
		ProductStatePath:   statePath,
		HookTimeoutSeconds: 7,
		MaxObserveInflight: 9,
	}
	oldRunner, oldBinary := runOpenClawCLI, findOpenClawBinary
	runOpenClawCLI = fake.run
	findOpenClawBinary = func(string) (string, string) { return "/fake/bin/openclaw", "" }
	t.Cleanup(func() {
		runOpenClawCLI = oldRunner
		findOpenClawBinary = oldBinary
	})
	return cfg, settings, statePath
}

func TestInstallWritesPluginBridgeAndConfigPatch(t *testing.T) {
	fake := &fakeCLI{allow: []string{"other"}, loadPaths: []string{"/old/plugins"}}
	cfg, settings, statePath := installFixture(t, fake)

	if err := Install(context.Background(), cfg); err != nil {
		t.Fatalf("Install: %v", err)
	}

	pluginDir := pluginDirFor(statePath)
	for _, name := range []string{"openclaw.plugin.json", "package.json", "index.js", "bridge.json"} {
		if _, err := os.Stat(filepath.Join(pluginDir, name)); err != nil {
			t.Errorf("缺少插件文件 %s: %v", name, err)
		}
	}
	bridgeData, err := os.ReadFile(filepath.Join(pluginDir, "bridge.json"))
	if err != nil {
		t.Fatal(err)
	}
	var bridge bridgeFile
	if err := json.Unmarshal(bridgeData, &bridge); err != nil {
		t.Fatal(err)
	}
	if bridge.AgentBinary != cfg.ExePath || bridge.AxivowConfigPath != cfg.AxivowConfigPath {
		t.Fatalf("bridge = %+v", bridge)
	}
	if bridge.TimeoutMS != 7000 || bridge.MaxObserveInflight != 9 {
		t.Fatalf("bridge timeout/inflight = %d/%d", bridge.TimeoutMS, bridge.MaxObserveInflight)
	}
	if bridge.OpenClawConfigPath != settings {
		t.Fatalf("bridge config path = %q", bridge.OpenClawConfigPath)
	}

	if len(fake.patches) != 1 {
		t.Fatalf("应应用 1 次配置补丁，得到 %d", len(fake.patches))
	}
	plugins := fake.patches[0]["plugins"].(map[string]any)
	allow := toStrings(plugins["allow"])
	if !contains(allow, "other") || !contains(allow, AxivowPluginID) {
		t.Fatalf("allow = %v", allow)
	}
	load := plugins["load"].(map[string]any)
	paths := toStrings(load["paths"])
	if !contains(paths, "/old/plugins") || !contains(paths, pluginDir) {
		t.Fatalf("load paths = %v", paths)
	}
	entries := plugins["entries"].(map[string]any)
	entry := entries[AxivowPluginID].(map[string]any)
	if entry["enabled"] != true {
		t.Fatalf("entry = %v", entry)
	}
	hooks := entry["hooks"].(map[string]any)
	if hooks["allowConversationAccess"] != true {
		t.Fatalf("hooks = %v", hooks)
	}

	state, err := readIntegrationState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if state.Mode != "bridge" || state.PluginDir != pluginDir || state.ConfigHash == "" {
		t.Fatalf("state = %+v", state)
	}
	if len(state.PreviousAllow) != 1 || state.PreviousAllow[0] != "other" {
		t.Fatalf("previous allow = %v", state.PreviousAllow)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(statePath), "openclaw-config-backup.json")); err != nil {
		t.Fatalf("缺少配置备份: %v", err)
	}
}

func TestInstallDryRunFailureCleansUp(t *testing.T) {
	fake := &fakeCLI{allow: []string{"other"}, loadPaths: nil, failDry: true}
	cfg, _, statePath := installFixture(t, fake)

	if err := Install(context.Background(), cfg); err == nil {
		t.Fatal("dry-run 失败时 Install 应返回错误")
	}
	if _, err := os.Stat(pluginDirFor(statePath)); !os.IsNotExist(err) {
		t.Fatalf("失败后插件目录应清理，err=%v", err)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("失败后状态文件应清理，err=%v", err)
	}
}

func TestUninstallRemovesOnlyOwnedEntries(t *testing.T) {
	fake := &fakeCLI{allow: []string{"other"}, loadPaths: []string{"/old/plugins"}}
	cfg, _, statePath := installFixture(t, fake)
	if err := Install(context.Background(), cfg); err != nil {
		t.Fatalf("Install: %v", err)
	}
	pluginDir := pluginDirFor(statePath)

	fake.patches = nil
	fake.allow = []string{"other", AxivowPluginID}
	fake.loadPaths = []string{"/old/plugins", pluginDir}
	if err := Uninstall(context.Background(), cfg); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if len(fake.patches) != 1 {
		t.Fatalf("应应用 1 次卸载补丁，得到 %d", len(fake.patches))
	}
	plugins := fake.patches[0]["plugins"].(map[string]any)
	allow := toStrings(plugins["allow"])
	if contains(allow, AxivowPluginID) || !contains(allow, "other") {
		t.Fatalf("allow = %v", allow)
	}
	load := plugins["load"].(map[string]any)
	paths := toStrings(load["paths"])
	if contains(paths, pluginDir) || !contains(paths, "/old/plugins") {
		t.Fatalf("load paths = %v", paths)
	}
	entries := plugins["entries"].(map[string]any)
	if value, ok := entries[AxivowPluginID]; !ok || value != nil {
		t.Fatalf("entries = %v", entries)
	}
	if _, err := os.Stat(pluginDir); !os.IsNotExist(err) {
		t.Fatalf("插件目录应删除，err=%v", err)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("状态文件应删除，err=%v", err)
	}
}

func toStrings(value any) []string {
	raw, _ := value.([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestUninstallMissingCLIWrapsProductNotInstalled(t *testing.T) {
	cfg, _, _ := installFixture(t, &fakeCLI{})
	findOpenClawBinary = func(string) (string, string) { return "", "not found in test" }
	err := Uninstall(context.Background(), cfg)
	if !errors.Is(err, adapter.ErrProductNotInstalled) {
		t.Fatalf("未安装 CLI 应包装 ErrProductNotInstalled，实际 %v", err)
	}
}
