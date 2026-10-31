package claudecode

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/agent/internal/modsbridge"
)

func TestInstallAndUninstallModsOnlyTouchesOwnedDir(t *testing.T) {
	claudeDir := t.TempDir()
	other := filepath.Join(claudeDir, "plugins", "other-plugin")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "plugin.json"), []byte(`{"name":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	dir, err := InstallMods(claudeDir, ModsBridge{URL: "http://127.0.0.1:47827/v1/mods", Capability: "cap-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !ModsInstalled(claudeDir) {
		t.Fatal("安装后应识别 Axivow Mods")
	}
	for _, name := range []string{"plugin.json", "index.js", "bridge.js"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("缺少 %s: %v", name, err)
		}
	}
	bridge, err := os.ReadFile(filepath.Join(dir, "bridge.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bridge), "cap-1") {
		t.Fatal("bridge.js 未包含 capability")
	}

	if err := UninstallMods(claudeDir); err != nil {
		t.Fatal(err)
	}
	if ModsInstalled(claudeDir) {
		t.Fatal("卸载后不应残留 Axivow Mods")
	}
	if _, err := os.Stat(filepath.Join(other, "plugin.json")); err != nil {
		t.Fatal("卸载误删了其他插件")
	}
}

func TestUninstallModsRefusesForeignDir(t *testing.T) {
	claudeDir := t.TempDir()
	dir := filepath.Join(claudeDir, "plugins", "axivow-mods")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"name":"not-ours"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UninstallMods(claudeDir); err == nil {
		t.Fatal("非 Axivow 所有的目录应拒绝删除")
	}
}

func TestInstallModsFromStateUsesBridgeProtocol(t *testing.T) {
	claudeDir := t.TempDir()
	statePath := filepath.Join(t.TempDir(), "mods-state.json")
	state := modsbridge.State{
		URL:        "http://127.0.0.1:47827/v1/mods",
		Capability: "mods-test-capability",
	}
	if err := modsbridge.SaveState(statePath, state); err != nil {
		t.Fatalf("写入 state 失败: %v", err)
	}

	dir, err := InstallModsFromState(claudeDir, statePath)
	if err != nil {
		t.Fatalf("从 state 安装失败: %v", err)
	}
	if !ModsInstalled(claudeDir) {
		t.Fatal("安装后应识别 Axivow Mods")
	}

	bridgeJS, err := os.ReadFile(filepath.Join(dir, "bridge.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bridgeJS), state.URL) || !strings.Contains(string(bridgeJS), state.Capability) {
		t.Fatalf("bridge.js 未包含 state 中的 url/capability: %s", bridgeJS)
	}

	pluginJS, err := os.ReadFile(filepath.Join(dir, "index.js"))
	if err != nil {
		t.Fatal(err)
	}
	plugin := string(pluginJS)
	if !strings.Contains(plugin, "x-axivow-capability") {
		t.Fatal("index.js 应携带 x-axivow-capability 请求头")
	}
	for _, event := range modsbridge.SubscribedEvents {
		if !strings.Contains(plugin, `"`+event+`"`) {
			t.Fatalf("index.js 缺少订阅事件 %q", event)
		}
	}
	for _, forbidden := range []string{"Authorization", "backend", "token-refresh"} {
		if strings.Contains(plugin, forbidden) {
			t.Fatalf("index.js 不应包含 %q（插件只 observe，不直连 Backend）", forbidden)
		}
	}
}

func TestInstallModsFromStateRequiresExistingState(t *testing.T) {
	claudeDir := t.TempDir()
	_, err := InstallModsFromState(claudeDir, filepath.Join(t.TempDir(), "missing.json"))
	if err == nil {
		t.Fatal("state 缺失时应拒绝安装，避免写入无对应桥接的 capability")
	}
	if ModsInstalled(claudeDir) {
		t.Fatal("安装失败时不应留下插件目录")
	}
}

func TestInstallModsRejectsNonLoopbackBridge(t *testing.T) {
	claudeDir := t.TempDir()
	cases := []ModsBridge{
		{URL: "http://192.0.2.10:47827/v1/mods", Capability: "cap-1"},
		{URL: "https://127.0.0.1:47827/v1/mods", Capability: "cap-1"},
		{URL: "http://127.0.0.1:47827/other", Capability: "cap-1"},
		{URL: "", Capability: "cap-1"},
		{URL: "http://127.0.0.1:47827/v1/mods", Capability: ""},
	}
	for _, bridge := range cases {
		if _, err := InstallMods(claudeDir, bridge); err == nil {
			t.Fatalf("bridge %+v 应被拒绝", bridge)
		}
	}
	if ModsInstalled(claudeDir) {
		t.Fatal("被拒绝的 bridge 不应写入插件")
	}
}

func TestModsManifestMatchesBridgeEvents(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "mods", "claude-code", "manifest.yaml"))
	if err != nil {
		t.Fatalf("读取 manifest 失败: %v", err)
	}
	var manifest struct {
		Spec struct {
			Mode             string   `yaml:"mode"`
			Verification     string   `yaml:"verification"`
			SubscribedEvents []string `yaml:"subscribedEvents"`
			PlannedEvents    []string `yaml:"plannedEvents"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("解析 manifest 失败: %v", err)
	}
	if manifest.Spec.Mode != "observe" {
		t.Fatalf("Mods adapter 必须是 observe 模式，得到 %q", manifest.Spec.Mode)
	}
	if manifest.Spec.Verification != "unverified" {
		t.Fatalf("真实 Mods runtime 验证前应保持 unverified，得到 %q", manifest.Spec.Verification)
	}
	if !slices.Equal(manifest.Spec.SubscribedEvents, modsbridge.SubscribedEvents) {
		t.Fatalf("manifest subscribedEvents 与 modsbridge.SubscribedEvents 不一致:\nmanifest=%v\nbridge=%v",
			manifest.Spec.SubscribedEvents, modsbridge.SubscribedEvents)
	}
	if !slices.Equal(manifest.Spec.PlannedEvents, modsbridge.PlannedEvents) {
		t.Fatalf("manifest plannedEvents 与 modsbridge.PlannedEvents 不一致:\nmanifest=%v\nbridge=%v",
			manifest.Spec.PlannedEvents, modsbridge.PlannedEvents)
	}
}
