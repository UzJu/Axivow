package claudecode

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestResolveClaudeBinaryFallsBackToUserLocal(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin", "claude")
	writeFixture(t, bin, "#!/bin/sh\n")
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := resolveClaudeBinary(home, func(string) (string, error) { return "", exec.ErrNotFound })
	if err != nil {
		t.Fatalf("resolveClaudeBinary: %v", err)
	}
	if got != bin {
		t.Fatalf("got %q, want %q", got, bin)
	}
}

func TestResolveClaudeBinaryNotFound(t *testing.T) {
	got, err := resolveClaudeBinary(t.TempDir(), func(string) (string, error) { return "", exec.ErrNotFound })
	if !errors.Is(err, exec.ErrNotFound) || got != "" {
		t.Fatalf("got %q err %v, want ErrNotFound", got, err)
	}
}

// TestDiscoveryInstallAsset 验证 CLI 安装资产记录产品、版本与安装路径。
func TestDiscoveryInstallAsset(t *testing.T) {
	home := t.TempDir()
	opts := testOptions(home)
	opts.lookPath = func(name string) (string, error) {
		if name != "claude" {
			return "", exec.ErrNotFound
		}
		return "/opt/claude/bin/claude", nil
	}
	opts.runVersion = func(_ context.Context, path string) ([]byte, error) {
		if path != "/opt/claude/bin/claude" {
			t.Fatalf("版本命令使用了错误路径 %q", path)
		}
		return []byte("2.1.287 (Claude Code)\n"), nil
	}

	snapshot := Discover(context.Background(), opts)
	if !snapshot.Complete {
		t.Fatal("正常安装发现应标记 complete")
	}
	a := findAsset(t, snapshot, inventory.AssetAgent, "claude:cli")
	if a.PermissionState != inventory.PermissionObserved {
		t.Fatalf("permission_state = %s，期望 observed", a.PermissionState)
	}
	if a.ProductVersion != "2.1.287" {
		t.Fatalf("product_version = %q，期望 2.1.287", a.ProductVersion)
	}
	if a.SourcePath != "/opt/claude/bin/claude" {
		t.Fatalf("安装路径 = %q", a.SourcePath)
	}
	if a.AgentProduct != productID {
		t.Fatalf("agent_product = %q", a.AgentProduct)
	}
}

// TestDiscoveryInstallAssetVersionFailure 验证版本读取失败时扫描不完整。
func TestDiscoveryInstallAssetVersionFailure(t *testing.T) {
	home := t.TempDir()
	opts := testOptions(home)
	opts.lookPath = func(string) (string, error) { return "/opt/claude/bin/claude", nil }
	opts.runVersion = func(context.Context, string) ([]byte, error) {
		return nil, context.DeadlineExceeded
	}

	snapshot := Discover(context.Background(), opts)
	if snapshot.Complete {
		t.Fatal("版本读取失败时不应标记 complete")
	}
	a := findAsset(t, snapshot, inventory.AssetAgent, "claude:cli")
	if _, ok := a.Metadata["version_error"]; !ok {
		t.Fatal("应记录 version_error 原因")
	}
}

// TestDiscoveryInstallNotFound 验证 PATH 中没有 claude 时属于成功扫描且没有
// 该资产，不产生 not_found 占位 Agent 资产。
func TestDiscoveryInstallNotFound(t *testing.T) {
	snapshot := Discover(context.Background(), testOptions(t.TempDir()))
	if !snapshot.Complete {
		t.Fatal("PATH 中没有 claude 属于可确认结果，不应使扫描不完整")
	}
	if agents := findAssets(snapshot, inventory.AssetAgent); len(agents) != 0 {
		t.Fatalf("未安装 Claude Code 时不应产生 Agent 资产：%#v", agents)
	}
}

// TestDiscoveryInstallResolveFailure 验证解析可执行文件失败时扫描不完整，
// 但不产生占位 Agent 资产。
func TestDiscoveryInstallResolveFailure(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.lookPath = func(string) (string, error) { return "", errors.New("permission denied") }
	snapshot := Discover(context.Background(), opts)
	if snapshot.Complete {
		t.Fatal("解析 claude 失败时不应标记 complete")
	}
	if agents := findAssets(snapshot, inventory.AssetAgent); len(agents) != 0 {
		t.Fatalf("检查失败时不应产生 Agent 资产：%#v", agents)
	}
}

// TestDiscoverySurfaceEvidence 验证只有找到实际证据的运行表面才产生资产；
// 没有证据的表面不产生 unsupported 资产，扫描仍保持完整。
func TestDiscoverySurfaceEvidence(t *testing.T) {
	home := canonicalTempDir(t)
	evidence := filepath.Join(home, "Applications", "Claude.app")
	if err := os.MkdirAll(evidence, 0o755); err != nil {
		t.Fatal(err)
	}
	opts := testOptions(home)
	opts.surfaceProbes = []surfaceProbe{
		{Surface: "desktop", Patterns: []string{evidence}},
		{Surface: "vs-code", Patterns: []string{filepath.Join(home, "missing-extension")}},
	}

	snapshot := Discover(context.Background(), opts)
	if !snapshot.Complete {
		t.Fatal("没有证据的表面属于成功扫描，不应标记不完整")
	}
	agents := findAssets(snapshot, inventory.AssetAgent)
	if len(agents) != 1 {
		t.Fatalf("Agent 资产数 = %d，期望仅 desktop 一项：%#v", len(agents), agents)
	}
	desktop := findAsset(t, snapshot, inventory.AssetAgent, "claude:desktop")
	if desktop.PermissionState != inventory.PermissionObserved {
		t.Fatalf("desktop permission_state = %s", desktop.PermissionState)
	}
	if desktop.SourcePath != evidence {
		t.Fatalf("desktop 证据路径 = %q", desktop.SourcePath)
	}
	for _, a := range agents {
		if a.SourceKey == "claude:vs-code" {
			t.Fatalf("无证据的 vs-code 不应产生 Agent 资产：%#v", a)
		}
	}
}

// TestDiscoverySurfaceProbeErrorIsIncomplete 验证检查安装证据失败时扫描不完整，
// 且不产生占位资产。
func TestDiscoverySurfaceProbeErrorIsIncomplete(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.surfaceProbes = []surfaceProbe{{Surface: "desktop", Patterns: []string{filepath.Join(t.TempDir(), "[")}}}
	snapshot := Discover(context.Background(), opts)
	if snapshot.Complete {
		t.Fatal("检查安装证据失败时不应标记 complete")
	}
	if agents := findAssets(snapshot, inventory.AssetAgent); len(agents) != 0 {
		t.Fatalf("检查失败时不应产生 Agent 资产：%#v", agents)
	}
}

// TestDiscoveryVSCodeVariantSurfaces 验证 VS Code 系各变体（含 Windsurf 与
// VSCode OSS）中的 Claude Code 扩展都被识别为同一个 vs-code 运行表面。
func TestDiscoveryVSCodeVariantSurfaces(t *testing.T) {
	for _, variant := range []string{".vscode", ".vscode-insiders", ".cursor", ".windsurf", ".vscode-oss"} {
		t.Run(variant, func(t *testing.T) {
			home := canonicalTempDir(t)
			ext := filepath.Join(home, variant, "extensions", "anthropic.claude-code-2.1.0")
			if err := os.MkdirAll(ext, 0o755); err != nil {
				t.Fatal(err)
			}
			writeExtensionManifest(t, ext, `{"publisher":"Anthropic","name":"claude-code","version":"2.1.0"}`)
			opts := testOptions(home)
			opts.surfaceProbes = defaultSurfaceProbes(home)

			snapshot := Discover(context.Background(), opts)
			if !snapshot.Complete {
				t.Fatal("存在扩展证据时应标记 complete")
			}
			a := findAsset(t, snapshot, inventory.AssetAgent, "claude:vs-code:"+ext)
			if a.SourcePath != ext {
				t.Fatalf("vs-code 证据路径 = %q，期望 %q", a.SourcePath, ext)
			}
			if a.Metadata["surface"] != "vs-code" {
				t.Fatalf("surface = %v，期望 vs-code", a.Metadata["surface"])
			}
			if a.AgentProduct != productID {
				t.Fatalf("agent_product = %q", a.AgentProduct)
			}
		})
	}
}

// TestJetBrainsRootsPerOS 验证三个平台的 JetBrains 用户数据根目录。
func TestJetBrainsRootsPerOS(t *testing.T) {
	home := t.TempDir()
	cases := map[string]string{
		"darwin":  "Library/Application Support/JetBrains",
		"windows": "AppData/Roaming/JetBrains",
		"linux":   ".local/share/JetBrains",
	}
	for goos, rel := range cases {
		roots := jetbrainsRoots(home, goos)
		if len(roots) != 1 || roots[0] != filepath.Join(home, filepath.FromSlash(rel)) {
			t.Errorf("jetbrainsRoots(%s) = %#v，期望 %q", goos, roots, filepath.Join(home, filepath.FromSlash(rel)))
		}
	}
}

// TestDiscoveryJetBrainsPluginSurface 验证 JetBrains IDE 插件目录中名称含
// claude 的条目被识别为 Agent 安装表面；目录名不含版本时标记 version_unparsed。
func TestDiscoveryJetBrainsPluginSurface(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "AppData", "Roaming", "JetBrains")
	pluginDir := filepath.Join(root, "IntelliJIdea2026.1", "plugins", "claude-code-jetbrains-plugin")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 无关插件与产品目录都不应产生资产。
	if err := os.MkdirAll(filepath.Join(root, "IntelliJIdea2026.1", "plugins", "com.intellij.maven"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "PyCharm2026.1", "plugins", "other"), 0o755); err != nil {
		t.Fatal(err)
	}

	opts := testOptions(home)
	opts.jetbrainsRoots = []string{root}
	snapshot := Discover(context.Background(), opts)
	if !snapshot.Complete {
		t.Fatal("JetBrains 插件目录可读时应标记 complete")
	}
	a := findAsset(t, snapshot, inventory.AssetAgent, "claude:jetbrains:IntelliJIdea2026.1/claude-code-jetbrains-plugin")
	if a.AgentProduct != productID {
		t.Fatalf("agent_product = %q，期望 %q", a.AgentProduct, productID)
	}
	if a.Metadata["surface"] != "jetbrains" {
		t.Fatalf("surface = %v，期望 jetbrains", a.Metadata["surface"])
	}
	if a.SourcePath != pluginDir {
		t.Fatalf("安装路径 = %q，期望 %q", a.SourcePath, pluginDir)
	}
	if a.PermissionState != inventory.PermissionObserved {
		t.Fatalf("permission_state = %s，期望 observed", a.PermissionState)
	}
	if a.ProductVersion != "" {
		t.Fatalf("无法从目录名解析版本时 product_version 应为空，实际 %q", a.ProductVersion)
	}
	if a.Metadata["version_unparsed"] != true {
		t.Fatal("无法解析版本时应标记 version_unparsed")
	}
	for _, asset := range findAssets(snapshot, inventory.AssetAgent) {
		if asset.Metadata["ide"] == "PyCharm2026.1" {
			t.Fatalf("不含 claude 插件的产品不应产生资产：%#v", asset)
		}
	}
}

// TestDiscoveryJetBrainsPluginVersion 验证插件目录名中的版本被解析为
// product_version，且不再标记 version_unparsed。
func TestDiscoveryJetBrainsPluginVersion(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Library", "Application Support", "JetBrains")
	if err := os.MkdirAll(filepath.Join(root, "GoLand2026.1", "plugins", "claude-code-1.4.2", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts := testOptions(home)
	opts.jetbrainsRoots = []string{root}

	snapshot := Discover(context.Background(), opts)
	a := findAsset(t, snapshot, inventory.AssetAgent, "claude:jetbrains:GoLand2026.1/claude-code-1.4.2")
	if a.ProductVersion != "1.4.2" {
		t.Fatalf("product_version = %q，期望 1.4.2", a.ProductVersion)
	}
	if _, ok := a.Metadata["version_unparsed"]; ok {
		t.Fatal("已解析版本时不应标记 version_unparsed")
	}
}

// TestParseVersionOutput 验证版本输出解析的常见形式。
func TestParseVersionOutput(t *testing.T) {
	cases := map[string]string{
		"2.1.287 (Claude Code)": "2.1.287",
		"Claude Code v2.1.287":  "2.1.287",
		"unknown":               "unknown",
	}
	for input, want := range cases {
		if got := parseVersionOutput(input); got != want {
			t.Errorf("parseVersionOutput(%q) = %q，期望 %q", input, got, want)
		}
	}
}

func TestDiscoveryVSCodeKeepsValidLocationsAfterInvalidEntry(t *testing.T) {
	home := canonicalTempDir(t)
	extensions := filepath.Join(home, ".vscode", "extensions")
	bad := filepath.Join(extensions, "anthropic.claude-code-0-invalid")
	first := filepath.Join(extensions, "anthropic.claude-code-2.1.328")
	second := filepath.Join(home, ".vscode-insiders", "extensions", "anthropic.claude-code-2.1.329")
	writeExtensionManifest(t, bad, `{"publisher":"other","name":"claude-code","version":"9.9.9"}`)
	writeExtensionManifest(t, first, `{"publisher":"Anthropic","name":"claude-code","version":"2.1.328"}`)
	writeExtensionManifest(t, second, `{"publisher":"Anthropic","name":"claude-code","version":"2.1.329"}`)
	opts := testOptions(home)
	opts.surfaceProbes = defaultSurfaceProbes(home)
	snapshot := Discover(context.Background(), opts)
	if snapshot.Complete {
		t.Fatal("invalid first manifest must leave the scan incomplete")
	}
	found := map[string]string{}
	for _, a := range snapshot.Assets {
		if a.AssetType == inventory.AssetAgent && a.Metadata["surface"] == "vs-code" {
			if a.Metadata["identity_source"] != "claude-vscode-manifest" || a.Metadata["version_source"] != "claude-vscode-manifest" || a.Metadata["canonical_install_path"] != a.SourcePath {
				t.Fatalf("incomplete location evidence: %+v", a)
			}
			found[a.SourcePath] = a.ProductVersion
		}
	}
	if len(found) != 2 || found[first] != "2.1.328" || found[second] != "2.1.329" {
		t.Fatal(found)
	}
}

func writeExtensionManifest(t *testing.T, dir, manifest string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
}

// canonicalTempDir 返回解析符号链接后的临时 home。发现流程会规范化证据路径
// （macOS 上 /var 是指向 /private/var 的符号链接），夹具与断言必须从同一物理
// 路径出发，否则同一文件会被当成两个路径。
func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("解析临时目录失败: %v", err)
	}
	return resolved
}
