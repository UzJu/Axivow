package deepseekharness

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const bundleName = "@axivow/dsh-security"

func writeFixture(t *testing.T, root string) {
	t.Helper()
	profileDir := filepath.Join(root, ".dsh", "profiles", "web")
	bundleDir := filepath.Join(profileDir, "node_modules", filepath.FromSlash(bundleName))
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(profileDir, "package.json"): `{"name":"web","dsh":{"profile":{"bundles":["` + bundleName + `"]}}}`,
		filepath.Join(bundleDir, "package.json"):  `{"name":"` + bundleName + `","version":"0.1.0","dsh":{"bundle":{"patch":"./cordis.patch.yml"}}}`,
		filepath.Join(bundleDir, "cordis.patch.yml"): `# test bundle
- insert:
    - id: axivow-security
      name: '@axivow/dsh-security'
      inject:
        - tools
      config:
        helperStatePath: !!js process.env.AXIVOW_HELPER
`,
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func options(root string) Options {
	return Options{
		Home:        root,
		HarnessHome: filepath.Join(root, ".dsh"),
		Profile:     "web",
		ResolveDSH:  func(string, string) (string, string) { return "/opt/dsh", "" },
		DetectDSH:   func(string, string) (string, string) { return "0.2.2-alpha.2", "" },
		NowFunction: func() time.Time { return time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC) },
	}
}

func assetByKey(assets []inventory.Asset, key string) (inventory.Asset, bool) {
	for _, asset := range assets {
		if asset.SourceKey == key {
			return asset, true
		}
	}
	return inventory.Asset{}, false
}

func TestDiscoverProfileBundleAndPluginRows(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root)
	snap := Discover(context.Background(), options(root))
	if !snap.Complete {
		t.Fatalf("snapshot incomplete: %+v", snap)
	}
	if snap.AgentProduct != productID {
		t.Fatalf("product = %q", snap.AgentProduct)
	}

	install, ok := assetByKey(snap.Assets, installAsset(installation{surface: "cli", key: "/opt/dsh"}).SourceKey)
	if !ok || install.ProductVersion != "0.2.2-alpha.2" {
		t.Fatalf("install asset = %+v (found=%v)", install, ok)
	}
	profile, ok := assetByKey(snap.Assets, "deepseek-harness:profile:web")
	if !ok {
		t.Fatal("profile asset missing")
	}
	// 各采集表面必须给出结论（observed / not_found / 具体缺口），不能再以
	// 一个永久 unresolved 列表代替实现。
	surfaces, ok := profile.Metadata["surface_coverage"].(map[string]any)
	if !ok {
		t.Fatalf("profile metadata = %v", profile.Metadata)
	}
	for _, surface := range []string{"skills", "instructions", "mcp_servers", "model_endpoints"} {
		if surfaces[surface] == nil {
			t.Fatalf("surface %q missing: %v", surface, surfaces)
		}
	}
	bundle, ok := assetByKey(snap.Assets, "deepseek-harness:bundle:"+bundleName)
	if !ok || bundle.Version != "0.1.0" {
		t.Fatalf("bundle asset = %+v (found=%v)", bundle, ok)
	}
	row, ok := assetByKey(snap.Assets, "deepseek-harness:plugin:"+keyOfRow(configRow{ID: "axivow-security", ProfileDir: filepath.Join(root, ".dsh", "profiles", "web")}))
	if !ok {
		t.Fatal("plugin row asset missing")
	}
	if row.Metadata["plugin_id"] != "axivow-security" {
		t.Fatalf("row metadata = %v", row.Metadata)
	}
	if row.Metadata["dynamic_config"] != true {
		t.Fatalf("dynamic config not flagged: %v", row.Metadata)
	}
}

func TestDiscoverMissingHarnessHomeIsEmptySuccess(t *testing.T) {
	root := t.TempDir()
	snap := Discover(context.Background(), options(root))
	if !snap.Complete {
		t.Fatal("missing harness home must be a successful empty scan")
	}
	if len(snap.Assets) != 1 {
		t.Fatalf("assets = %d, want only the install evidence", len(snap.Assets))
	}
}

// 产品未安装是正常状态，不是可观测性缺口：缺少 CLI 且没有任何 Harness
// 数据时，快照必须是成功空扫描，不能合成 not_found 安装占位。
func TestDiscoverMissingCLIProducesNoAssets(t *testing.T) {
	root := t.TempDir()
	opts := options(root)
	opts.ResolveDSH = func(string, string) (string, string) {
		return "", "未在 PATH 或用户目录中发现 dsh CLI"
	}
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("missing CLI with no profiles must be a successful empty scan")
	}
	if len(snap.Assets) != 0 {
		t.Fatalf("assets = %d, want none: an absent product must not be reported as an asset", len(snap.Assets))
	}
}

// 显式配置的 CLI 路径不存在属于“声明存在但缺失”，仍要上报为缺口。
func TestDiscoverConfiguredMissingCLIIsCoverageGap(t *testing.T) {
	root := t.TempDir()
	opts := options(root)
	opts.BinaryPath = filepath.Join(root, "missing", "dsh")
	opts.ResolveDSH = func(string, string) (string, string) {
		return "", "配置的 integrations.deepseek_harness.binary_path 不存在或不是文件"
	}
	snap := Discover(context.Background(), opts)
	install, ok := assetByKey(snap.Assets, "deepseek-harness:install:cli")
	if !ok {
		t.Fatal("configured but missing CLI must be reported as coverage evidence")
	}
	if install.PermissionState != inventory.PermissionNotFound {
		t.Fatalf("permission_state = %q, want %q", install.PermissionState, inventory.PermissionNotFound)
	}
}

// 缺少 CLI 不应抹掉真实缺口：profile 明确声明了 bundle 但磁盘缺失时，
// 该 bundle 的 not_found 仍要上报，供平台展示“声明存在但读不到”。
func TestDiscoverMissingCLIKeepsDeclaredBundleGap(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root)
	if err := os.RemoveAll(filepath.Join(root, ".dsh", "profiles", "web", "node_modules")); err != nil {
		t.Fatal(err)
	}
	opts := options(root)
	opts.ResolveDSH = func(string, string) (string, string) {
		return "", "未在 PATH 或用户目录中发现 dsh CLI"
	}
	snap := Discover(context.Background(), opts)
	if _, ok := assetByKey(snap.Assets, "deepseek-harness:install:cli"); ok {
		t.Fatal("absent CLI must not produce an install asset")
	}
	bundle, ok := assetByKey(snap.Assets, "deepseek-harness:bundle:"+bundleName)
	if !ok {
		t.Fatal("declared but missing bundle must still be reported")
	}
	if bundle.PermissionState != inventory.PermissionNotFound {
		t.Fatalf("bundle permission_state = %q, want %q", bundle.PermissionState, inventory.PermissionNotFound)
	}
}

func TestDiscoverMalformedBundlePatchIsIncomplete(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root)
	patchPath := filepath.Join(root, ".dsh", "profiles", "web", "node_modules", filepath.FromSlash(bundleName), "cordis.patch.yml")
	if err := os.WriteFile(patchPath, []byte("- insert: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := Discover(context.Background(), options(root))
	if snap.Complete {
		t.Fatal("unparsable bundle patch must make the snapshot incomplete")
	}
}

func TestDiscoverRejectsUnsafeBundleName(t *testing.T) {
	root := t.TempDir()
	profileDir := filepath.Join(root, ".dsh", "profiles", "web")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"web","dsh":{"profile":{"bundles":["../../outside"]}}}`
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := Discover(context.Background(), options(root))
	if snap.Complete {
		t.Fatal("an unsafe bundle name must make the snapshot incomplete")
	}
	asset, ok := assetByKey(snap.Assets, "deepseek-harness:bundle:../../outside")
	if !ok {
		t.Fatal("unsafe bundle name must still be reported")
	}
	if asset.Metadata["reason"] != "invalid_bundle_name" {
		t.Fatalf("metadata = %v", asset.Metadata)
	}
}

func TestDiscoverRejectsUnsafePatchPath(t *testing.T) {
	root := t.TempDir()
	profileDir := filepath.Join(root, ".dsh", "profiles", "web")
	bundleDir := filepath.Join(profileDir, "node_modules", filepath.FromSlash(bundleName))
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"web","dsh":{"profile":{"bundles":["` + bundleName + `"]}}}`
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	bundleManifest := `{"name":"` + bundleName + `","dsh":{"bundle":{"patch":"../../../../outside.yml"}}}`
	if err := os.WriteFile(filepath.Join(bundleDir, "package.json"), []byte(bundleManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := Discover(context.Background(), options(root))
	if snap.Complete {
		t.Fatal("an escaping patch path must make the snapshot incomplete")
	}
}

func TestParsePatchDoesNotEvaluateJSExpressions(t *testing.T) {
	rows, dynamic, err := parsePatch([]byte("- insert:\n    - id: demo\n      name: '@demo/plugin'\n      config:\n        x: !!js process.exit(1)\n"))
	if err != nil {
		t.Fatalf("parsePatch: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != "demo" || rows[0].Name != "@demo/plugin" {
		t.Fatalf("rows = %+v", rows)
	}
	if !dynamic {
		t.Fatal("!!js expression must be reported as dynamic")
	}
}
