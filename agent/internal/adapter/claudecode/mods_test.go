package claudecode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
