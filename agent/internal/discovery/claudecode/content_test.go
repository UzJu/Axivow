package claudecode

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// TestSkillDirectoryManifest 验证 Skill 目录清单记录 path+size+sha256，
// 二进制与超限文件只计数不读取。
func TestSkillDirectoryManifest(t *testing.T) {
	home := t.TempDir()
	skillDir := filepath.Join(home, ".claude", "skills", "demo")
	writeFixture(t, filepath.Join(skillDir, "SKILL.md"), "# Demo\n")
	writeFixture(t, filepath.Join(skillDir, "helper.txt"), "hello")
	if err := os.WriteFile(filepath.Join(skillDir, "binary.bin"), []byte{0, 1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(skillDir, "huge.txt"), strings.Repeat("x", int(maxManifestFileBytes)+1))

	snapshot := Discover(context.Background(), testOptions(home))
	var skill inventory.Asset
	for _, a := range snapshot.Assets {
		if a.AssetType == inventory.AssetSkill && strings.Contains(a.SourcePath, "demo") {
			skill = a
			break
		}
	}
	if skill.AssetID == "" {
		t.Fatal("未发现 demo Skill 资产")
	}
	files, ok := skill.Metadata["manifest_files"].([]map[string]any)
	if !ok {
		t.Fatalf("manifest_files 类型 = %T", skill.Metadata["manifest_files"])
	}
	if len(files) != 2 {
		t.Fatalf("清单文件数 = %d，期望 2（SKILL.md + helper.txt）：%#v", len(files), files)
	}
	var helper map[string]any
	for _, f := range files {
		if f["path"] == "helper.txt" {
			helper = f
		}
		if f["path"] == "binary.bin" || f["path"] == "huge.txt" {
			t.Fatalf("二进制/超限文件不应进入清单：%#v", f)
		}
	}
	if helper == nil {
		t.Fatal("清单缺少 helper.txt")
	}
	if helper["size"] != int64(5) {
		t.Fatalf("helper.txt size = %#v", helper["size"])
	}
	if helper["sha256"] != hashBytes([]byte("hello")) {
		t.Fatalf("helper.txt sha256 = %#v", helper["sha256"])
	}
	if skill.Metadata["manifest_skipped_binary"] != 1 {
		t.Fatalf("manifest_skipped_binary = %#v", skill.Metadata["manifest_skipped_binary"])
	}
	if skill.Metadata["manifest_skipped_oversized"] != 1 {
		t.Fatalf("manifest_skipped_oversized = %#v", skill.Metadata["manifest_skipped_oversized"])
	}
	if skill.Metadata["manifest_hash"] == "" || skill.Metadata["manifest_hash"] == nil {
		t.Fatal("清单应记录整体哈希")
	}
	if skill.Metadata["manifest_complete"] != true {
		t.Fatalf("有意跳过的二进制/超限文件不应使清单读取失败：%#v", skill.Metadata["manifest_complete"])
	}
	skipped, ok := skill.Metadata["manifest_skipped_files"].([]map[string]any)
	if !ok || len(skipped) != 2 {
		t.Fatalf("应记录被跳过文件的路径与大小：%#v", skill.Metadata["manifest_skipped_files"])
	}
}

// TestPluginDirectoryManifestSkipsNodeModules 验证插件清单跳过依赖树。
func TestPluginDirectoryManifestSkipsNodeModules(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".claude", "plugins", "demo")
	writeFixture(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"demo","version":"1.0.0"}`)
	writeFixture(t, filepath.Join(root, "agent.md"), "# agent\n")
	writeFixture(t, filepath.Join(root, "node_modules", "dep", "index.js"), "module.exports = 1\n")
	writeFixture(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins":{"demo":true}}`)

	snapshot := Discover(context.Background(), testOptions(home))
	plugin := findAsset(t, snapshot, inventory.AssetPlugin, "plugin:demo")
	if plugin.Metadata["manifest_hash"] == nil {
		t.Fatalf("插件资产缺少目录清单：%#v", plugin.Metadata)
	}
	files, ok := plugin.Metadata["manifest_files"].([]map[string]any)
	if !ok {
		t.Fatalf("manifest_files 类型 = %T", plugin.Metadata["manifest_files"])
	}
	for _, f := range files {
		if strings.Contains(f["path"].(string), "node_modules") {
			t.Fatalf("清单不应包含 node_modules：%#v", f)
		}
	}
}

// TestNPMProjectPackages 验证从 package.json 与 package-lock.json 读取
// 包名@版本，且不执行 npm。
func TestNPMProjectPackages(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	writeFixture(t, filepath.Join(ws, "package.json"), `{
		"name": "demo-app",
		"version": "2.0.0",
		"dependencies": {"left-pad": "^1.3.0", "@scope/pkg": "~2.1.0"},
		"devDependencies": {"vite": "^5.0.0"}
	}`)
	writeFixture(t, filepath.Join(ws, "package-lock.json"), `{
		"lockfileVersion": 3,
		"packages": {
			"": {"name": "demo-app", "version": "2.0.0"},
			"node_modules/left-pad": {"version": "1.3.0"},
			"node_modules/@scope/pkg": {"version": "2.1.4"},
			"node_modules/vite": {"version": "5.4.0"}
		}
	}`)

	snapshot := Discover(context.Background(), testOptions(home, ws))

	expected := map[string]string{
		"left-pad":   "1.3.0",
		"@scope/pkg": "2.1.4",
		"vite":       "5.4.0",
	}
	var packages []inventory.Asset
	for _, a := range snapshot.Assets {
		if a.AssetType == inventory.AssetPlugin && a.Metadata["kind"] == "npm_package" {
			packages = append(packages, a)
		}
	}
	if len(packages) != len(expected) {
		t.Fatalf("npm 包资产数 = %d，期望 %d：%#v", len(packages), len(expected), packages)
	}
	seen := map[string]inventory.Asset{}
	for _, a := range packages {
		seen[a.Metadata["package"].(string)] = a
	}
	for name, version := range expected {
		a, ok := seen[name]
		if !ok {
			t.Fatalf("未发现 npm 包 %s", name)
		}
		if a.Version != version {
			t.Errorf("%s 版本 = %q，期望锁定版本 %q", name, a.Version, version)
		}
		if a.Metadata["lockfile"] != "package-lock.json" || a.Metadata["lockfile_state"] != "parsed" {
			t.Errorf("%s 锁文件证据 = %#v", name, a.Metadata)
		}
	}
	if seen["vite"].Metadata["dev"] != true {
		t.Error("vite 应标记 dev 依赖")
	}
	if seen["left-pad"].Metadata["declared_spec"] != "^1.3.0" {
		t.Errorf("left-pad declared_spec = %#v", seen["left-pad"].Metadata["declared_spec"])
	}
}

// TestNPXCachePackages 验证 npx 缓存清单中的包被采集。
func TestNPXCachePackages(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".npm", "_npx", "abc123", "package.json"), `{
		"dependencies": {"@modelcontextprotocol/server-filesystem": "1.2.3"}
	}`)

	snapshot := Discover(context.Background(), testOptions(home))
	var found inventory.Asset
	for _, a := range snapshot.Assets {
		if a.AssetType == inventory.AssetPlugin && a.Metadata["package"] == "@modelcontextprotocol/server-filesystem" {
			found = a
			break
		}
	}
	if found.AssetID == "" {
		t.Fatal("未发现 npx 缓存包")
	}
	if found.Version != "1.2.3" {
		t.Fatalf("npx 包版本 = %q", found.Version)
	}
	if found.Metadata["source"] != "npx_cache" {
		t.Fatalf("npx 包 source = %#v", found.Metadata["source"])
	}
}

// TestPackageManifestParseFailureIsIncomplete 验证 package.json 损坏时
// 产生可解释资产且扫描不完整。
func TestPackageManifestParseFailureIsIncomplete(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	writeFixture(t, filepath.Join(ws, "package.json"), `{invalid`)

	snapshot := Discover(context.Background(), testOptions(home, ws))
	if snapshot.Complete {
		t.Fatal("package.json 解析失败时不应标记 complete")
	}
	found := false
	for _, a := range snapshot.Assets {
		if a.Metadata["kind"] == "npm_package_manifest" {
			found = true
			if a.PermissionState != inventory.PermissionUnsupported {
				t.Fatalf("损坏清单 permission_state = %s", a.PermissionState)
			}
		}
	}
	if !found {
		t.Fatal("损坏的 package.json 应产生可解释资产")
	}
}
