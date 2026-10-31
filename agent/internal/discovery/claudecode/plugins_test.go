package claudecode

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// TestDiscoveryPluginManifestAndSkills 验证插件 manifest 与插件内 Skill 被发现，
// 并与 settings.enabledPlugins 去重为单个插件资产。
func TestDiscoveryPluginManifestAndSkills(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins":{"demo":true,"plain":true}}`)
	writeFixture(t, filepath.Join(home, ".claude", "plugins", "cache", "demo", ".claude-plugin", "plugin.json"), `{
  "name": "demo",
  "version": "1.2.3",
  "commands": ["one", "two"],
  "agents": ["a"],
  "skills": "skills",
  "hooks": {"PreToolUse": []},
  "mcpServers": {"srv": {}}
}`)
	writeFixture(t, filepath.Join(home, ".claude", "plugins", "cache", "demo", "skills", "alpha", "SKILL.md"), "# Alpha\n")
	// 同名插件的另一个缓存版本：Skill 资产必须使用不同的 source key / AssetID。
	writeFixture(t, filepath.Join(home, ".claude", "plugins", "cache", "demo2", ".claude-plugin", "plugin.json"), `{
  "name": "demo",
  "version": "1.0.0",
  "skills": "skills"
}`)
	writeFixture(t, filepath.Join(home, ".claude", "plugins", "cache", "demo2", "skills", "alpha", "SKILL.md"), "# Alpha old\n")
	// 根目录 plugin.json 形式也要发现。
	writeFixture(t, filepath.Join(home, ".claude", "plugins", "plain", "plugin.json"), `{"name":"plain","version":"0.1.0"}`)

	snapshot := Discover(context.Background(), testOptions(home))
	plugins := findAssets(snapshot, inventory.AssetPlugin)
	if len(plugins) != 2 {
		t.Fatalf("插件资产数 = %d，期望 2（settings 与 manifest 应按名称合并）", len(plugins))
	}
	demo := findAsset(t, snapshot, inventory.AssetPlugin, "plugin:demo")
	if demo.Version != "1.2.3" {
		t.Fatalf("插件版本 = %q", demo.Version)
	}
	if demo.SourceHash == "" || demo.SourcePath == "" {
		t.Fatal("插件应记录 manifest 路径与哈希")
	}
	components, ok := demo.Metadata["components"].(map[string]int)
	if !ok {
		t.Fatalf("components 类型异常：%#v", demo.Metadata["components"])
	}
	if components["commands"] != 2 || components["agents"] != 1 || components["mcpServers"] != 1 {
		t.Fatalf("components = %#v", components)
	}

	skillPath := filepath.Join(home, ".claude", "plugins", "cache", "demo", "skills", "alpha", "SKILL.md")
	var skill inventory.Asset
	found := false
	for _, a := range findAssets(snapshot, inventory.AssetSkill) {
		if a.SourcePath == skillPath {
			skill = a
			found = true
		}
	}
	if !found {
		t.Fatal("未发现插件内的 Skill 资产")
	}
	if skill.SourceScope != scopedScope("plugin-skills", home) {
		t.Fatalf("插件 Skill scope = %q", skill.SourceScope)
	}
	if skill.ContentState != "pending_upload" || skill.ContentHash == "" {
		t.Fatal("插件 Skill 应带 pending_upload 与内容哈希")
	}

	skills := findAssets(snapshot, inventory.AssetSkill)
	if len(skills) != 2 {
		t.Fatalf("插件 Skill 数 = %d，期望 2（同名插件的两个缓存版本各一个）", len(skills))
	}
	ids := map[string]bool{}
	for _, a := range snapshot.Assets {
		if ids[a.AssetID] {
			t.Fatalf("快照内出现重复 AssetID %s（%s/%s）", a.AssetID, a.SourceScope, a.SourceKey)
		}
		ids[a.AssetID] = true
	}
}

// TestDiscoveryPluginsOnlyEnabled 验证只有已启用插件进入资产清单；未启用或未
// 列出的 marketplace 插件及其 Skill 不产生资产；启停冲突时只标记、不确认启用。
func TestDiscoveryPluginsOnlyEnabled(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".claude", "settings.json"), `{
  "enabledPlugins": {
    "on@marketplace": true,
    "off@marketplace": false,
    "conflict@marketplace-a": true,
    "conflict@marketplace-b": false,
    "enabled-by-local@marketplace": false,
    "disabled-by-local@marketplace": true
  }
}`)
	writeFixture(t, filepath.Join(home, ".claude", "settings.local.json"), `{
  "enabledPlugins": {
    "enabled-by-local@marketplace": true,
    "disabled-by-local@marketplace": false
  }
}`)
	pluginsRoot := filepath.Join(home, ".claude", "plugins", "cache")
	names := []string{"on", "off", "stale", "conflict", "enabled-by-local", "disabled-by-local"}
	for _, name := range names {
		dir := filepath.Join(pluginsRoot, name)
		writeFixture(t, filepath.Join(dir, ".claude-plugin", "plugin.json"),
			`{"name":"`+name+`","version":"1.0.0","skills":"skills"}`)
		writeFixture(t, filepath.Join(dir, "skills", name, "SKILL.md"), "# "+name+"\n")
	}

	snapshot := Discover(context.Background(), testOptions(home))
	plugins := findAssets(snapshot, inventory.AssetPlugin)
	states := map[string]any{}
	for _, p := range plugins {
		name, _ := p.Metadata["plugin"].(string)
		states[name] = p.Metadata["enabled"]
		switch name {
		case "conflict":
			if p.Metadata["enabled_unknown"] != true {
				t.Fatalf("启停冲突插件应标记 enabled_unknown：%#v", p.Metadata)
			}
		case "on", "enabled-by-local":
			if p.Metadata["enabled"] != true {
				t.Fatalf("已启用插件应标记 enabled=true：%#v", p.Metadata)
			}
		}
	}
	if len(plugins) != 3 || states["on"] != true || states["conflict"] != false || states["enabled-by-local"] != true {
		t.Fatalf("插件资产不符合预期：%#v", states)
	}
	for _, disabled := range []string{"off", "stale", "disabled-by-local"} {
		if _, ok := states[disabled]; ok {
			t.Fatalf("未启用插件 %s 不应产生资产：%#v", disabled, states)
		}
	}

	skills := findAssets(snapshot, inventory.AssetSkill)
	if len(skills) != 2 {
		t.Fatalf("只应扫描已启用插件的 Skill：%#v", skills)
	}
	for _, skill := range skills {
		if !strings.Contains(skill.SourcePath, filepath.Join("cache", "on")) &&
			!strings.Contains(skill.SourcePath, filepath.Join("cache", "enabled-by-local")) {
			t.Fatalf("扫描了未启用插件的 Skill：%s", skill.SourcePath)
		}
	}
}

// TestDiscoveryPluginsUnknownEnablementNotEnabled 验证 settings 无法解析时
// 插件资产不得标记为已启用，也不扫描其 Skill。
func TestDiscoveryPluginsUnknownEnablementNotEnabled(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".claude", "settings.json"), `{invalid json`)
	dir := filepath.Join(home, ".claude", "plugins", "cache", "demo")
	writeFixture(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"demo","version":"1.0.0","skills":"skills"}`)
	writeFixture(t, filepath.Join(dir, "skills", "alpha", "SKILL.md"), "# alpha\n")

	snapshot := Discover(context.Background(), testOptions(home))
	if snapshot.Complete {
		t.Fatal("settings 解析失败时不应标记 complete")
	}
	plugin := findAsset(t, snapshot, inventory.AssetPlugin, "plugin:demo")
	if plugin.Metadata["enabled"] != false || plugin.Metadata["enabled_unknown"] != true {
		t.Fatalf("未知启用状态应标记 enabled=false/enabled_unknown=true：%#v", plugin.Metadata)
	}
	if skills := findAssets(snapshot, inventory.AssetSkill); len(skills) != 0 {
		t.Fatalf("启用状态未知时不应扫描插件 Skill：%#v", skills)
	}
}
