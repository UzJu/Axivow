package workbuddy

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestPluginsDistinguishInstalledAndEnabled(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	writeFixture(t, filepath.Join(root, "plugins", "installed_plugins.json"),
		`{"plugins":{"alpha@market":{"version":"1.2.0","installPath":"/tmp/alpha"},"beta@market":{}}}`)
	writeFixture(t, filepath.Join(root, "settings.json"),
		`{"enabledPlugins":{"alpha@market":true,"gamma@market":true,"beta@market":false}}`)
	writeFixture(t, filepath.Join(root, "marketplaces", "market", "alpha", "plugin.json"),
		`{"name":"alpha","version":"1.2.0","hooks":{},"commands":[1,2]}`)
	writeFixture(t, filepath.Join(root, "marketplaces", "market", "gamma", "plugin.json"),
		`{"name":"gamma","version":"2.0.0"}`)
	writeFixture(t, filepath.Join(root, "marketplaces", "market", "delta", "plugin.json"),
		`{"name":"delta"}`)

	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("合法插件配置不应使快照不完整")
	}

	alpha := findAsset(t, snap, inventory.AssetPlugin, "workbuddy:plugin:alpha")
	if alpha.Metadata["installed"] != true || alpha.Metadata["enabled"] != true {
		t.Fatalf("alpha installed/enabled = %+v", alpha.Metadata)
	}
	if alpha.Metadata["has_hooks"] != true {
		t.Fatalf("alpha has_hooks = %+v", alpha.Metadata)
	}
	if alpha.Version != "1.2.0" {
		t.Fatalf("alpha version = %q", alpha.Version)
	}
	components, _ := alpha.Metadata["components"].(map[string]int)
	if components["commands"] != 2 {
		t.Fatalf("alpha components = %+v", alpha.Metadata["components"])
	}

	beta := findAsset(t, snap, inventory.AssetPlugin, "workbuddy:plugin:beta")
	if beta.Metadata["installed"] != true || beta.Metadata["enabled"] != false {
		t.Fatalf("beta installed/enabled = %+v", beta.Metadata)
	}

	gamma := findAsset(t, snap, inventory.AssetPlugin, "workbuddy:plugin:gamma")
	if gamma.Metadata["enabled"] != true {
		t.Fatalf("gamma enabled = %+v", gamma.Metadata)
	}
	if gamma.Metadata["installed"] != false {
		t.Fatalf("gamma 未出现在安装记录中，应明确 installed=false: %+v", gamma.Metadata)
	}
	if gamma.Metadata["installed_unknown"] != nil {
		t.Fatalf("安装记录可读时不应标记 installed_unknown: %+v", gamma.Metadata)
	}

	if _, ok := findAssetOptional(snap, inventory.AssetPlugin, "workbuddy:plugin:delta"); ok {
		t.Fatal("仅在 marketplace 出现、未安装未启用的插件不应成为资产")
	}
}

func TestInstalledPluginsBrokenMarksIncomplete(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	writeFixture(t, filepath.Join(root, "plugins", "installed_plugins.json"), `{"plugins":`)
	writeFixture(t, filepath.Join(root, "settings.json"), `{"enabledPlugins":{"alpha":true}}`)

	snap := Discover(context.Background(), testOptions(home))
	if snap.Complete {
		t.Fatal("无法解析的 installed_plugins.json 应使快照不完整")
	}
	var found bool
	for _, a := range snap.Assets {
		if a.AssetType == inventory.AssetPlugin && a.PermissionState == inventory.PermissionUnsupported {
			found = true
		}
	}
	if !found {
		t.Fatal("应产出 broken 插件资产")
	}
	// settings 仍可读，已启用插件应继续被发现，但安装状态未知。
	alpha := findAsset(t, snap, inventory.AssetPlugin, "workbuddy:plugin:alpha")
	if alpha.Metadata["installed_unknown"] != true {
		t.Fatalf("安装记录不可读时应标记 installed_unknown: %+v", alpha.Metadata)
	}
}

// TestInstalledPluginsDirectFormIgnoresMetadataKeys 验证无 plugins 包装时，
// version/format 等元数据键不会被当成插件。
func TestInstalledPluginsDirectFormIgnoresMetadataKeys(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	writeFixture(t, filepath.Join(root, "plugins", "installed_plugins.json"),
		`{"version":1,"format":"v2","alpha@market":{"version":"1.0.0"}}`)

	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("合法 installed_plugins.json 不应使快照不完整")
	}
	plugins := findAssets(snap, inventory.AssetPlugin)
	if len(plugins) != 1 {
		t.Fatalf("插件资产数 = %d, want 1: %+v", len(plugins), plugins)
	}
	if plugins[0].Metadata["plugin"] != "alpha" {
		t.Fatalf("plugin = %+v, want alpha", plugins[0].Metadata["plugin"])
	}
	if plugins[0].Version != "1.0.0" {
		t.Fatalf("version = %q", plugins[0].Version)
	}
}
