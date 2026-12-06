package kilocode

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	adapterkilocode "github.com/UzJu/Axivow/agent/internal/adapter/kilocode"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const testSecretJSONC = "sk-jsonc-secret-must-not-appear"
const testSecretJSON = "sk-kilo-secret-must-not-appear"
const testSecretPlugin = "sk-plugin-secret-must-not-appear"

func testGlobalConfigDir(home string) string {
	return filepath.Join(home, ".config", "kilo")
}

func noBinaryProber(t *testing.T) prober {
	t.Helper()
	return prober{
		lookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		detectVersion: func(string) (string, string) {
			t.Fatal("未找到二进制时不得执行版本探测")
			return "", ""
		},
		globalConfigDir:   testGlobalConfigDir,
		installCandidates: func(string) []string { return nil },
	}
}

func installedProber(version string) prober {
	return prober{
		lookPath: func(name string) (string, error) {
			if name == "kilo" {
				return "/opt/kilo/bin/kilo", nil
			}
			return "", exec.ErrNotFound
		},
		detectVersion:     func(string) (string, string) { return version, "" },
		globalConfigDir:   testGlobalConfigDir,
		installCandidates: func(string) []string { return nil },
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("创建目录 %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入 %s: %v", path, err)
	}
}

func findAssetByKey(t *testing.T, snapshot inventory.Snapshot, sourceKey string) inventory.Asset {
	t.Helper()
	for _, asset := range snapshot.Assets {
		if asset.SourceKey == sourceKey {
			return asset
		}
	}
	t.Fatalf("快照中缺少 source_key=%q；实际资产：%v", sourceKey, assetKeys(snapshot))
	return inventory.Asset{}
}

func findAssetsByKind(snapshot inventory.Snapshot, kind string) []inventory.Asset {
	var out []inventory.Asset
	for _, asset := range snapshot.Assets {
		if asset.Metadata["kind"] == kind {
			out = append(out, asset)
		}
	}
	return out
}

func assetKeys(snapshot inventory.Snapshot) []string {
	keys := make([]string, 0, len(snapshot.Assets))
	for _, asset := range snapshot.Assets {
		keys = append(keys, asset.SourceKey)
	}
	return keys
}

func snapshotJSON(t *testing.T, snapshot inventory.Snapshot) string {
	t.Helper()
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("序列化快照: %v", err)
	}
	return string(data)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestScanConfigFilesRecordPathSizeHashAndSymlink(t *testing.T) {
	home := t.TempDir()
	kiloJSON := `{"mcp":{"local-server":{"type":"local","command":["npx","srv"]}},` +
		`"provider":{"kilo-provider":{"options":{"apiKey":"` + testSecretJSON + `"}}}}`
	writeTestFile(t, filepath.Join(home, ".config", "kilo", "kilo.json"), kiloJSON)
	writeTestFile(t, filepath.Join(home, ".config", "kilo", "kilo.jsonc"), `{/*`+
		testSecretJSONC+`*/ "mcp": {"jsonc-only": {}}}`)
	writeTestFile(t, filepath.Join(home, ".config", "kilo", "opencode.json"), `{"mcp":{"opencode-srv":{}}}`)
	writeTestFile(t, filepath.Join(home, ".config", "kilo", "opencode.jsonc"), `{}`)

	snapshot := scan(home, nil, installedProber("7.8.18"))
	if !snapshot.Complete {
		t.Fatalf("合法 config 扫描应 complete；资产：%v", assetKeys(snapshot))
	}
	if snapshot.SourceScope != "kilocode" || snapshot.AgentProduct != "kilocode" {
		t.Fatalf("SourceScope/AgentProduct = %q/%q", snapshot.SourceScope, snapshot.AgentProduct)
	}
	if !strings.HasPrefix(snapshot.ScanID, "kilocode-") {
		t.Fatalf("ScanID = %q，应以 kilocode- 开头", snapshot.ScanID)
	}

	for _, name := range []string{"kilo.json", "kilo.jsonc", "opencode.json", "opencode.jsonc"} {
		asset := findAssetByKey(t, snapshot, "kilocode:config:"+name)
		wantPath := filepath.Join(home, ".config", "kilo", name)
		if asset.SourcePath != wantPath {
			t.Fatalf("%s SourcePath = %q，期望 %q", name, asset.SourcePath, wantPath)
		}
		content, err := os.ReadFile(wantPath)
		if err != nil {
			t.Fatalf("读取测试文件: %v", err)
		}
		if asset.SourceHash != sha256Hex(content) {
			t.Fatalf("%s SourceHash = %q，期望 %q", name, asset.SourceHash, sha256Hex(content))
		}
		if got := asset.Metadata["size_bytes"]; got != int64(len(content)) {
			t.Fatalf("%s size_bytes = %v，期望 %d", name, got, len(content))
		}
		if got := asset.Metadata["symlink"]; got != false {
			t.Fatalf("%s symlink = %v，期望 false", name, got)
		}
		if got := asset.Metadata["kind"]; got != "config_file" {
			t.Fatalf("%s kind = %v，期望 config_file", name, got)
		}
	}

	// 只有严格 JSON 的 kilo.json 可解析 MCP 名称；JSONC 与 opencode.json 不解析。
	mcp := findAssetByKey(t, snapshot, "kilocode:mcp:local-server")
	if mcp.AssetType != inventory.AssetMCPServer {
		t.Fatalf("MCP asset_type = %q", mcp.AssetType)
	}
	for _, key := range []string{"kilocode:mcp:jsonc-only", "kilocode:mcp:opencode-srv"} {
		for _, asset := range snapshot.Assets {
			if asset.SourceKey == key {
				t.Fatalf("不应从 JSONC/opencode.json 解析出 %q", key)
			}
		}
	}

	// 安装/版本证据与文件内容密钥都不得泄漏到快照。
	install := findAssetByKey(t, snapshot, "kilocode:install:cli")
	if install.ProductVersion != "7.8.18" || install.SourcePath != "/opt/kilo/bin/kilo" {
		t.Fatalf("安装证据 = %+v", install)
	}
	all := snapshotJSON(t, snapshot)
	for _, secret := range []string{testSecretJSON, testSecretJSONC} {
		if strings.Contains(all, secret) {
			t.Fatalf("快照泄漏了密钥 %q", secret)
		}
	}
}

func TestScanNeverParsesJSONC(t *testing.T) {
	home := t.TempDir()
	// 带注释和尾逗号的 JSONC：若被解析会失败；其中 mcp 名称也不得出现。
	writeTestFile(t, filepath.Join(home, ".config", "kilo", "kilo.jsonc"),
		"{\n  // secret: "+testSecretJSONC+"\n  \"mcp\": {\"jsonc-only\": {}},\n}")

	snapshot := scan(home, nil, noBinaryProber(t))
	if !snapshot.Complete {
		t.Fatal("JSONC 只记录存在与哈希，不应使扫描不完整")
	}
	asset := findAssetByKey(t, snapshot, "kilocode:config:kilo.jsonc")
	if asset.Metadata["format"] != "jsonc" {
		t.Fatalf("format = %v，期望 jsonc", asset.Metadata["format"])
	}
	if asset.SourceHash == "" {
		t.Fatal("JSONC 仍应记录 SHA-256")
	}
	for _, candidate := range snapshot.Assets {
		if candidate.SourceKey == "kilocode:mcp:jsonc-only" {
			t.Fatal("不得解析 JSONC 中的 MCP 名称")
		}
	}
}

func TestScanStrictJSONParseFailureFallsBackToHashAndSize(t *testing.T) {
	home := t.TempDir()
	// 含 JSONC 注释的 .json 文件不是合法 JSON，解析必须失败并回退到哈希/大小。
	broken := "{\n  // invalid JSON\n  \"mcp\": {\"broken\": {}},\n" +
		"  \"provider\": {\"x\": {\"options\": {\"apiKey\": \"" + testSecretJSON + "\"}}}\n}"
	writeTestFile(t, filepath.Join(home, ".config", "kilo", "kilo.json"), broken)

	snapshot := scan(home, nil, noBinaryProber(t))
	if snapshot.Complete {
		t.Fatal("严格 JSON 解析失败应标记扫描不完整")
	}
	asset := findAssetByKey(t, snapshot, "kilocode:config:kilo.json")
	if asset.SourceHash != sha256Hex([]byte(broken)) {
		t.Fatal("解析失败仍应记录文件哈希")
	}
	if asset.Metadata["size_bytes"] != int64(len(broken)) {
		t.Fatal("解析失败仍应记录文件大小")
	}
	if asset.Metadata["parse_failed"] != true {
		t.Fatalf("parse_failed = %v，期望 true", asset.Metadata["parse_failed"])
	}
	if strings.Contains(snapshotJSON(t, snapshot), testSecretJSON) {
		t.Fatal("解析失败原因/快照不得包含配置内容")
	}
}

func TestScanProjectPluginsAreRiskAssets(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	pluginBody := "export default { secret: '" + testSecretPlugin + "' };\n"
	writeTestFile(t, filepath.Join(workspace, ".kilo", "plugin", "evil.js"), pluginBody)
	writeTestFile(t, filepath.Join(workspace, ".kilo", "plugins", "evil.ts"), pluginBody)
	writeTestFile(t, filepath.Join(workspace, ".kilocode", "plugin", "legacy.js"), pluginBody)
	writeTestFile(t, filepath.Join(workspace, ".kilo", "plugin", "README.md"), pluginBody)
	link := filepath.Join(workspace, ".kilo", "plugin", "linked.js")
	wantPlugins := 3
	if runtime.GOOS != "windows" {
		if err := os.Symlink("evil.js", link); err != nil {
			t.Logf("跳过符号链接断言（无法创建链接）：%v", err)
		} else {
			wantPlugins = 4
		}
	}

	snapshot := scan(home, []string{workspace}, noBinaryProber(t))
	if !snapshot.Complete {
		t.Fatalf("项目插件扫描应 complete；资产：%v", assetKeys(snapshot))
	}
	plugins := findAssetsByKind(snapshot, "project_plugin")
	if len(plugins) != wantPlugins {
		t.Fatalf("project_plugin 资产数 = %d，期望 %d：%v", len(plugins), wantPlugins, assetKeys(snapshot))
	}
	for _, asset := range plugins {
		if asset.AssetType != inventory.AssetPlugin {
			t.Fatalf("%s asset_type = %q，期望 plugin", asset.SourceKey, asset.AssetType)
		}
		if asset.Metadata["risk_asset"] != true {
			t.Fatalf("%s risk_asset = %v，期望 true", asset.SourceKey, asset.Metadata["risk_asset"])
		}
		if asset.SourceHash == "" {
			t.Fatalf("%s 缺少 SHA-256", asset.SourceKey)
		}
		if asset.Metadata["size_bytes"] != int64(len(pluginBody)) {
			t.Fatalf("%s size_bytes = %v", asset.SourceKey, asset.Metadata["size_bytes"])
		}
	}
	if wantPlugins == 4 {
		linked := findAssetByKey(t, snapshot, "kilocode:project_plugin:.kilo/plugin/linked.js")
		if linked.Metadata["symlink"] != true {
			t.Fatalf("符号链接插件 symlink = %v，期望 true", linked.Metadata["symlink"])
		}
	}
	for _, asset := range snapshot.Assets {
		if strings.HasSuffix(asset.SourceKey, "README.md") {
			t.Fatal("非 js/ts 文件不得作为插件资产")
		}
	}
	if strings.Contains(snapshotJSON(t, snapshot), testSecretPlugin) {
		t.Fatal("快照不得包含插件文件内容")
	}
}

func TestScanDedupesWorkspacesAndKeepsStableIDs(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	writeTestFile(t, filepath.Join(workspace, ".kilo", "kilo.json"), `{"mcp":{"srv":{}}}`)
	writeTestFile(t, filepath.Join(workspace, ".kilo", "plugin", "a.js"), "export default {};\n")

	duplicates := []string{workspace, workspace + string(filepath.Separator), workspace + "/."}
	first := scan(home, duplicates, noBinaryProber(t))
	firstConfig := findAssetByKey(t, first, "kilocode:config:.kilo/kilo.json")
	if len(findAssetsByKind(first, "project_plugin")) != 1 {
		t.Fatalf("重复 workspace 应去重：%v", assetKeys(first))
	}

	second := scan(home, duplicates, noBinaryProber(t))
	secondConfig := findAssetByKey(t, second, "kilocode:config:.kilo/kilo.json")
	if firstConfig.AssetID != secondConfig.AssetID {
		t.Fatalf("AssetID 不稳定：%q != %q", firstConfig.AssetID, secondConfig.AssetID)
	}
	if len(first.Assets) != len(second.Assets) {
		t.Fatalf("两次扫描资产数不同：%d != %d", len(first.Assets), len(second.Assets))
	}
}

func TestScanMissingSourcesIsCompleteAndEmpty(t *testing.T) {
	snapshot := scan(t.TempDir(), nil, noBinaryProber(t))
	if !snapshot.Complete {
		t.Fatal("没有 Kilo 安装/配置属于成功空发现")
	}
	if len(snapshot.Assets) != 0 {
		t.Fatalf("空 home 不应产生资产：%v", assetKeys(snapshot))
	}
	if snapshot.SourceScope != "kilocode" || snapshot.AgentProduct != "kilocode" {
		t.Fatalf("SourceScope/AgentProduct = %q/%q", snapshot.SourceScope, snapshot.AgentProduct)
	}
	if snapshot.ObservedAt.IsZero() {
		t.Fatal("ObservedAt 不能为零值")
	}
}

func TestScanVersionProbeFailureIsIncomplete(t *testing.T) {
	home := t.TempDir()
	probe := prober{
		lookPath: func(name string) (string, error) {
			if name == "kilo" {
				return "/opt/kilo/bin/kilo", nil
			}
			return "", exec.ErrNotFound
		},
		detectVersion:     func(string) (string, string) { return "", "执行 kilo --version 超时" },
		globalConfigDir:   testGlobalConfigDir,
		installCandidates: func(string) []string { return nil },
	}
	snapshot := scan(home, nil, probe)
	if snapshot.Complete {
		t.Fatal("版本探测失败应标记扫描不完整")
	}
	install := findAssetByKey(t, snapshot, "kilocode:install:cli")
	if install.Metadata["version_error"] != "执行 kilo --version 超时" {
		t.Fatalf("version_error = %v", install.Metadata["version_error"])
	}
}

// TestResolveBinaryFindsWindowsNPMShim 用合成 home 验证 Windows 全局 npm 安装：
// 守护进程 PATH 不含 %APPDATA%\npm，但 kilo.cmd 必须仍被发现。
func TestResolveBinaryFindsWindowsNPMShim(t *testing.T) {
	home := t.TempDir()
	shim := filepath.Join(home, "AppData", "Roaming", "npm", "kilo.cmd")
	if err := os.MkdirAll(filepath.Dir(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shim, []byte("@echo off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	candidates := func(home string) []string { return installCandidatesForOS(home, "windows") }
	path, command, err := resolveBinaryForOS(
		home, "", func(string) (string, error) { return "", exec.ErrNotFound }, candidates, "windows")
	if err != nil || path != shim {
		t.Fatalf("path = %q command = %q err = %v，期望 %q", path, command, err, shim)
	}
	if command != "kilo" {
		t.Fatalf("command = %q，期望 kilo", command)
	}
}

func TestScanFindsInstallFromUserLocalBin(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".local", "bin", "kilo")
	writeTestFile(t, path, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatalf("设置可执行权限: %v", err)
	}
	probe := prober{
		lookPath:          func(string) (string, error) { return "", exec.ErrNotFound },
		detectVersion:     func(string) (string, string) { return "7.8.18", "" },
		globalConfigDir:   testGlobalConfigDir,
		installCandidates: func(string) []string { return []string{path} },
	}
	snapshot := scan(home, nil, probe)
	if !snapshot.Complete {
		t.Fatalf("找到用户本地安装应 complete：%v", assetKeys(snapshot))
	}
	install := findAssetByKey(t, snapshot, "kilocode:install:cli")
	if install.SourcePath != path {
		t.Fatalf("安装路径 = %q，期望 %q", install.SourcePath, path)
	}
	if install.ProductVersion != "7.8.18" {
		t.Fatalf("版本 = %q，期望 7.8.18", install.ProductVersion)
	}
}

func TestScanUsesResolvedCandidatePathForVersionProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不支持 /bin/sh 测试脚本")
	}
	home := t.TempDir()
	path := filepath.Join(home, ".local", "bin", "kilo")
	writeTestFile(t, path, "#!/bin/sh\necho \"kilo 7.8.18\"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatalf("设置可执行权限: %v", err)
	}

	// PATH 找不到，但候选目录解析到二进制：版本必须来自该已解析路径，而不是
	// 退回 PATH 查找。
	snapshot := scan(home, nil, prober{
		lookPath:          func(string) (string, error) { return "", exec.ErrNotFound },
		detectVersion:     adapterkilocode.DetectVersionAt,
		globalConfigDir:   testGlobalConfigDir,
		installCandidates: func(string) []string { return []string{path} },
	})
	if !snapshot.Complete {
		t.Fatalf("已解析路径探测成功应 complete：%v", assetKeys(snapshot))
	}
	install := findAssetByKey(t, snapshot, "kilocode:install:cli")
	if install.SourcePath != path {
		t.Fatalf("安装路径 = %q，期望 %q", install.SourcePath, path)
	}
	if install.ProductVersion != "7.8.18" {
		t.Fatalf("版本 = %q，期望 7.8.18", install.ProductVersion)
	}
	if install.Metadata["install_path"] != path || install.Metadata["surface"] != "cli" {
		t.Fatalf("安装元数据 = %+v", install.Metadata)
	}
}

func TestScanWithOptionsUsesConfiguredBinaryPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不支持 /bin/sh 测试脚本")
	}
	home := t.TempDir()
	path := filepath.Join(home, "vendor", "bin", "kilo")
	writeTestFile(t, path, "#!/bin/sh\necho \"kilo 7.9.1\"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatalf("设置可执行权限: %v", err)
	}
	// 同时提供包元数据，使测试不依赖宿主机是否全局安装 @kilocode/cli。
	writeTestFile(t, filepath.Join(home, "vendor", "package.json"),
		`{"name":"vendor-cli","version":"7.9.1"}`)

	// integrations.kilocode.binary_path 不在 PATH、也不在默认候选目录中。
	snapshot := ScanWithOptions(Options{Home: home, BinaryPath: path})
	if !snapshot.Complete {
		t.Fatalf("配置路径探测成功应 complete：%v", assetKeys(snapshot))
	}
	install := findAssetByKey(t, snapshot, "kilocode:install:cli")
	if install.SourcePath != path || install.ProductVersion != "7.9.1" {
		t.Fatalf("安装证据 = %+v", install)
	}
}

// TestScanReadsPackageVersionWhenNodeCLIUnavailable 模拟实机根因：CLI 是 Node
// 脚本、守护进程 PATH 无 node，但安装目录的 package.json 可读。版本必须来自包
// 元数据，且不得执行 Node CLI。
func TestScanReadsPackageVersionWhenNodeCLIUnavailable(t *testing.T) {
	home := t.TempDir()
	pkgDir := filepath.Join(home, ".local", "lib", "node_modules", "@kilocode", "cli")
	writeTestFile(t, filepath.Join(pkgDir, "package.json"),
		`{"name":"@kilocode/cli","version":"7.8.18"}`)
	binary := filepath.Join(pkgDir, "bin", "kilo")
	writeTestFile(t, binary, "#!/usr/bin/env node\nprocess.exit(1)\n")
	if err := os.Chmod(binary, 0o755); err != nil {
		t.Fatalf("设置可执行权限: %v", err)
	}

	snapshot := scan(home, nil, prober{
		lookPath:          func(string) (string, error) { return "", exec.ErrNotFound },
		detectVersion:     func(string) (string, string) { t.Fatal("package.json 可读时不应执行 Node CLI"); return "", "" },
		packageVersion:    installPackageVersion,
		globalConfigDir:   testGlobalConfigDir,
		installCandidates: func(string) []string { return []string{binary} },
	})
	if !snapshot.Complete {
		t.Fatalf("包元数据提供版本时应 complete：%v", assetKeys(snapshot))
	}
	install := findAssetByKey(t, snapshot, "kilocode:install:cli")
	if install.ProductVersion != "7.8.18" {
		t.Fatalf("版本 = %q，期望来自 package.json 的 7.8.18", install.ProductVersion)
	}
	if install.Metadata["version_error"] != nil {
		t.Fatalf("不应有 version_error: %+v", install.Metadata)
	}
}

// TestInstallPackageVersionResolvesSymlink 覆盖实机的符号链接入口：
// ~/.local/bin/kilo -> @kilocode/cli/bin/kilo。
func TestInstallPackageVersionResolvesSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 创建符号链接需要额外权限")
	}
	home := t.TempDir()
	pkgDir := filepath.Join(home, ".local", "lib", "node_modules", "@kilocode", "cli")
	writeTestFile(t, filepath.Join(pkgDir, "package.json"),
		`{"name":"@kilocode/cli","version":"7.8.18"}`)
	binary := filepath.Join(pkgDir, "bin", "kilo")
	writeTestFile(t, binary, "#!/usr/bin/env node\nprocess.exit(1)\n")
	if err := os.Chmod(binary, 0o755); err != nil {
		t.Fatalf("设置可执行权限: %v", err)
	}
	link := filepath.Join(home, ".local", "bin", "kilo")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binary, link); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}

	version, reason := installPackageVersion(home, link)
	if version != "7.8.18" {
		t.Fatalf("符号链接入口版本 = %q（%s），期望 7.8.18", version, reason)
	}
}

func TestScanInstallLookupErrorIsIncomplete(t *testing.T) {
	probe := prober{
		lookPath: func(string) (string, error) {
			return "", errors.New("permission denied")
		},
		detectVersion: func(string) (string, string) {
			t.Fatal("查找失败时不得执行版本探测")
			return "", ""
		},
		globalConfigDir:   testGlobalConfigDir,
		installCandidates: func(string) []string { return nil },
	}
	snapshot := scan(t.TempDir(), nil, probe)
	if snapshot.Complete {
		t.Fatal("安装查找错误不得报告完整")
	}
}

func TestScanDanglingPluginSymlinkIsBroken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 创建符号链接需要额外权限")
	}
	workspace := t.TempDir()
	dir := filepath.Join(workspace, ".kilo", "plugin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("创建插件目录: %v", err)
	}
	if err := os.Symlink("missing.js", filepath.Join(dir, "broken.js")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}

	snapshot := scan(t.TempDir(), []string{workspace}, noBinaryProber(t))
	if snapshot.Complete {
		t.Fatal("悬空插件符号链接应标记扫描不完整")
	}
	asset := findAssetByKey(t, snapshot, "kilocode:project_plugin:.kilo/plugin/broken.js")
	if asset.PermissionState != inventory.PermissionUnsupported {
		t.Fatalf("permission_state = %q，期望 unsupported", asset.PermissionState)
	}
	if asset.Metadata["kind"] != "project_plugin" || asset.Metadata["symlink"] != true {
		t.Fatalf("悬空链接证据不正确：%v", asset.Metadata)
	}
}

func TestScanUnreadablePluginDirProducesEvidence(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的 ReadDir 文件路径错误不使用 ENOTDIR 语义")
	}
	workspace := t.TempDir()
	// 把插件目录位置写成普通文件：ReadDir 失败，但必须留下证据而不是静默跳过。
	writeTestFile(t, filepath.Join(workspace, ".kilo", "plugin"), "not a directory")

	snapshot := scan(t.TempDir(), []string{workspace}, noBinaryProber(t))
	if snapshot.Complete {
		t.Fatal("不可读插件目录应标记扫描不完整")
	}
	asset := findAssetByKey(t, snapshot, "kilocode:project_plugin_dir:.kilo/plugin")
	if asset.PermissionState != inventory.PermissionDenied {
		t.Fatalf("permission_state = %q，期望 permission_denied", asset.PermissionState)
	}
	if asset.Metadata["kind"] != "project_plugin_dir" || asset.Metadata["risk_asset"] != true {
		t.Fatalf("不可读目录证据不正确：%v", asset.Metadata)
	}
}

func TestScanOversizedConfigIsTruncated(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".config", "kilo", "kilo.json")
	oversized := bytes.Repeat([]byte(" "), int(maxEvidenceBytes)+1)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("创建配置目录: %v", err)
	}
	if err := os.WriteFile(path, oversized, 0o600); err != nil {
		t.Fatalf("写入超大配置: %v", err)
	}

	snapshot := scan(home, nil, noBinaryProber(t))
	if snapshot.Complete {
		t.Fatal("超大配置文件不得报告完整")
	}
	asset := findAssetByKey(t, snapshot, "kilocode:config:kilo.json")
	if asset.Metadata["truncated"] != true || asset.Metadata["parse_failed"] != true {
		t.Fatalf("超大配置证据不正确：%v", asset.Metadata)
	}
	if asset.Metadata["size_bytes"] != int64(len(oversized)) {
		t.Fatalf("size_bytes = %v，期望 %d", asset.Metadata["size_bytes"], len(oversized))
	}
	if asset.SourceHash == "" {
		t.Fatal("截断时仍应记录前缀哈希")
	}
}
