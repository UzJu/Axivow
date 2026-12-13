package cline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestDiscoverVSCodeExtensionUsesExtensionsJSON(t *testing.T) {
	home := t.TempDir()
	extDir := filepath.Join(home, ".vscode", "extensions")
	cliDir := filepath.Join(extDir, "saoudrizwan.claude-dev-4.1.26")
	writeFile(t, filepath.Join(cliDir, "package.json"), `{"version":"4.1.26"}`, 0o600)
	writeFile(t, filepath.Join(extDir, "other.ext-1.0.0", "package.json"), `{}`, 0o600)
	writeFile(t, filepath.Join(extDir, "extensions.json"), `[
		{"identifier":{"id":"other.ext"},"version":"1.0.0","relativeLocation":"other.ext-1.0.0"},
		{"identifier":{"id":"saoudrizwan.claude-dev"},"version":"4.1.26","location":{"path":`+jsonString(cliDir)+`}}
	]`, 0o600)

	snap := discoverWith(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("合法 extensions.json 不应使快照不完整")
	}
	key := "cline:install:vscode:code:" + shortFingerprint(home)
	a, ok := findAsset(snap.Assets, key)
	if !ok {
		t.Fatalf("缺少 VS Code 扩展资产: %+v", snap.Assets)
	}
	if a.ProductVersion != "4.1.26" {
		t.Fatalf("版本 = %q", a.ProductVersion)
	}
	if a.SourcePath != cliDir {
		t.Fatalf("安装路径 = %q, want %q", a.SourcePath, cliDir)
	}
	if a.Metadata["version_source"] != "extensions_json" {
		t.Fatalf("版本来源 = %+v", a.Metadata["version_source"])
	}
	if a.Metadata["surface"] != "vs-code" || a.Metadata["variant"] != "code" {
		t.Fatalf("运行表面 = %+v", a.Metadata)
	}
	if a.Metadata["extension_id"] != "saoudrizwan.claude-dev" {
		t.Fatalf("扩展 ID = %+v", a.Metadata["extension_id"])
	}
	if a.AssetType != inventory.AssetAgent || a.AgentProduct != "cline" {
		t.Fatalf("资产类型/产品错误: %+v", a)
	}
}

func TestDiscoverVSCodeExtensionDirectoryFallback(t *testing.T) {
	home := t.TempDir()
	extDir := filepath.Join(home, ".cursor", "extensions", "saoudrizwan.claude-dev-3.36.0")
	writeFile(t, filepath.Join(extDir, "package.json"), `{"version":"3.36.0"}`, 0o600)

	snap := discoverWith(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("目录回退不应使快照不完整")
	}
	a, ok := findAsset(snap.Assets, "cline:install:vscode:cursor:"+shortFingerprint(home))
	if !ok {
		t.Fatalf("缺少 Cursor 扩展资产: %+v", snap.Assets)
	}
	if a.ProductVersion != "3.36.0" || a.Metadata["version_source"] != "extensions_dir" {
		t.Fatalf("版本/来源错误: %q %+v", a.ProductVersion, a.Metadata["version_source"])
	}
}

func TestDiscoverVSCodeVariants(t *testing.T) {
	home := t.TempDir()
	variants := map[string]string{
		"code":     ".vscode",
		"insiders": ".vscode-insiders",
		"cursor":   ".cursor",
		"windsurf": ".windsurf",
		"vscodium": ".vscode-oss",
	}
	for _, dir := range variants {
		writeFile(t, filepath.Join(home, dir, "extensions", "saoudrizwan.claude-dev-4.1.26", "package.json"),
			`{"version":"4.1.26"}`, 0o600)
	}
	snap := discoverWith(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("五个变体目录都应可读")
	}
	seen := map[string]bool{}
	for variant, dir := range variants {
		a, ok := findAsset(snap.Assets, "cline:install:vscode:"+variant+":"+shortFingerprint(home))
		if !ok {
			t.Fatalf("缺少变体 %s（%s）的安装资产: %+v", variant, dir, snap.Assets)
		}
		if a.Metadata["variant"] != variant {
			t.Fatalf("变体标记 = %+v", a.Metadata["variant"])
		}
		seen[a.AssetID] = true
	}
	if len(seen) != len(variants) {
		t.Fatalf("不同变体应产生不同 AssetID: %+v", seen)
	}
}

func TestDiscoverMalformedExtensionsJSONIsIncompleteAndFallsBack(t *testing.T) {
	home := t.TempDir()
	extDir := filepath.Join(home, ".vscode", "extensions")
	writeFile(t, filepath.Join(extDir, "extensions.json"), `not = [valid`, 0o600)
	writeFile(t, filepath.Join(extDir, "saoudrizwan.claude-dev-4.1.26", "package.json"), `{"version":"4.1.26"}`, 0o600)

	snap := discoverWith(context.Background(), testOptions(home))
	if snap.Complete {
		t.Fatal("无法解析的 extensions.json 应使快照不完整")
	}
	if _, ok := findAsset(snap.Assets, "cline:install:vscode:code:"+shortFingerprint(home)); !ok {
		t.Fatal("解析失败后仍应回退到目录扫描")
	}
}

func TestDiscoverCLIFromNPMGlobal(t *testing.T) {
	// 发现流程会规范化模块路径（macOS 上 /var 指向 /private/var），home 必须
	// 同为解析后的物理路径，夹具与断言才会指向同一个安装位置。
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("解析临时目录失败: %v", err)
	}
	writeFile(t, filepath.Join(home, ".npm-global", "lib", "node_modules", "cline", "package.json"),
		`{"name":"cline","version":"3.0.74"}`, 0o600)

	opts := testOptions(home)
	opts.moduleCandidates = []string{filepath.Join(home, ".npm-global", "lib", "node_modules", "cline")}
	snap := discoverWith(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("可解析的 package.json 不应使快照不完整")
	}
	a, ok := findAsset(snap.Assets, "cline:install:cli:"+shortFingerprint(canonicalClineKey(opts.moduleCandidates[0])))
	if !ok {
		t.Fatalf("缺少 CLI 安装资产: %+v", snap.Assets)
	}
	if a.ProductVersion != "3.0.74" || a.Metadata["version_source"] != "package_json" {
		t.Fatalf("CLI 版本/来源错误: %q %+v", a.ProductVersion, a.Metadata["version_source"])
	}
	if a.Metadata["surface"] != "cli" {
		t.Fatalf("surface = %+v", a.Metadata["surface"])
	}
}

func TestDiscoverCLIFromPATHWithoutVersion(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin", "cline")
	writeFile(t, bin, "#!/bin/sh\n", 0o755)
	opts := testOptions(home)
	opts.lookPath = func(string) (string, error) { return bin, nil }

	snap := discoverWith(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("只找到 PATH 可执行文件不属于读取/解析失败")
	}
	a, ok := findAsset(snap.Assets, "cline:install:cli:"+shortFingerprint(home))
	if !ok {
		t.Fatalf("缺少 PATH CLI 资产: %+v", snap.Assets)
	}
	if a.SourcePath != bin {
		t.Fatalf("install path = %q", a.SourcePath)
	}
	if a.ProductVersion != "" || a.Metadata["version_source"] != "unknown" {
		t.Fatalf("无法确定版本时应标记 unknown: %q %+v", a.ProductVersion, a.Metadata["version_source"])
	}
}

func TestDiscoverCLIPathLookupErrors(t *testing.T) {
	home := t.TempDir()
	opts := testOptions(home)
	opts.lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	if snap := discoverWith(context.Background(), opts); !snap.Complete {
		t.Fatal("确认未安装属于成功的空发现")
	}

	opts.lookPath = func(string) (string, error) { return "", errors.New("permission denied") }
	if snap := discoverWith(context.Background(), opts); snap.Complete {
		t.Fatal("无法完成 PATH 检查时应使快照不完整")
	}
}

func TestDiscoverJetBrainsDarwin(t *testing.T) {
	home := t.TempDir()
	jar := filepath.Join(home, "Library", "Application Support", "JetBrains", "IntelliJIdea2024.1", "plugins", "cline", "lib", "cline-2.0.9.jar")
	writeFile(t, jar, "PK", 0o600)

	snap := discoverWith(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("JetBrains 插件目录可读时应完整")
	}
	a, ok := findAsset(snap.Assets, "cline:install:jetbrains:IntelliJIdea2024.1:"+shortFingerprint(home))
	if !ok {
		t.Fatalf("缺少 JetBrains 插件资产: %+v", snap.Assets)
	}
	if a.ProductVersion != "2.0.9" || a.Metadata["version_source"] != "jar_filename" {
		t.Fatalf("JetBrains 版本/来源错误: %q %+v", a.ProductVersion, a.Metadata["version_source"])
	}
	if a.Metadata["surface"] != "jetbrains" || a.SourcePath != jar {
		t.Fatalf("JetBrains 元数据错误: %+v", a.Metadata)
	}
}

func TestDiscoverJetBrainsLinuxAndWindowsPaths(t *testing.T) {
	linuxHome := t.TempDir()
	writeFile(t, filepath.Join(linuxHome, ".local", "share", "JetBrains", "PyCharm2024.1", "plugins", "cline", "lib", "cline-2.0.9.jar"), "PK", 0o600)
	opts := testOptions(linuxHome)
	opts.GOOS = "linux"
	if _, ok := findAsset(discoverWith(context.Background(), opts).Assets,
		"cline:install:jetbrains:PyCharm2024.1:"+shortFingerprint(linuxHome)); !ok {
		t.Fatal("缺少 Linux JetBrains 插件资产")
	}

	winHome := t.TempDir()
	writeFile(t, filepath.Join(winHome, "AppData", "Roaming", "JetBrains", "GoLand2024.1", "plugins", "cline", "lib", "cline-2.0.9.jar"), "PK", 0o600)
	opts = testOptions(winHome)
	opts.GOOS = "windows"
	if _, ok := findAsset(discoverWith(context.Background(), opts).Assets,
		"cline:install:jetbrains:GoLand2024.1:"+shortFingerprint(winHome)); !ok {
		t.Fatal("缺少 Windows JetBrains 插件资产")
	}
}

func TestDiscoverDesktopInfoPlist(t *testing.T) {
	home := t.TempDir()
	bundle := filepath.Join(home, "Applications", "Cline.app")
	writeFile(t, filepath.Join(bundle, "Contents", "Info.plist"), `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>bot.cline.app</string>
	<key>CFBundleShortVersionString</key>
	<string>0.0.49</string>
</dict>
</plist>
`, 0o600)

	opts := testOptions(home)
	opts.appDirs = []string{filepath.Join(home, "Applications")}
	snap := discoverWith(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("合法 Info.plist 不应使快照不完整")
	}
	a, ok := findAsset(snap.Assets, "cline:install:desktop:"+shortFingerprint(bundle))
	if !ok {
		t.Fatalf("缺少 Desktop 安装资产: %+v", snap.Assets)
	}
	if a.ProductVersion != "0.0.49" || a.Metadata["version_source"] != "info_plist" {
		t.Fatalf("Desktop 版本/来源错误: %q %+v", a.ProductVersion, a.Metadata["version_source"])
	}
	if a.Metadata["bundle_id"] != "bot.cline.app" || a.Metadata["surface"] != "desktop" {
		t.Fatalf("Desktop 元数据错误: %+v", a.Metadata)
	}
}

func TestDiscoverDesktopBinaryPlistFallsBackToPackageJSON(t *testing.T) {
	home := t.TempDir()
	bundle := filepath.Join(home, "Applications", "Cline.app")
	writeFile(t, filepath.Join(bundle, "Contents", "Info.plist"), "bplist00\x00\x01", 0o600)
	writeFile(t, filepath.Join(bundle, "Contents", "Resources", "app", "package.json"), `{"name":"cline","version":"0.0.49"}`, 0o600)

	opts := testOptions(home)
	opts.appDirs = []string{filepath.Join(home, "Applications")}
	snap := discoverWith(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("二进制 plist 可用 package.json 回退时应完整")
	}
	a, ok := findAsset(snap.Assets, "cline:install:desktop:"+shortFingerprint(bundle))
	if !ok {
		t.Fatalf("缺少 Desktop 安装资产: %+v", snap.Assets)
	}
	if a.ProductVersion != "0.0.49" || a.Metadata["version_source"] != "app_package_json" {
		t.Fatalf("回退版本/来源错误: %q %+v", a.ProductVersion, a.Metadata["version_source"])
	}
	if a.Metadata["info_plist_format"] != "binary" {
		t.Fatalf("plist 格式 = %+v", a.Metadata["info_plist_format"])
	}
}

func TestDiscoverDesktopWindowsAndLinuxMarkedUnknown(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		home := t.TempDir()
		opts := testOptions(home)
		opts.GOOS = goos
		snap := discoverWith(context.Background(), opts)
		if !snap.Complete {
			t.Fatalf("%s: 未验证的 Desktop 表面属于 unknown 而不是读取失败", goos)
		}
		found := false
		for _, s := range snap.Scopes {
			if s.ScopeKey == "cline-desktop" && !s.Complete && s.Reason != "" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s: 应以 scope 记录 Desktop 表面 unknown: %+v", goos, snap.Scopes)
		}
	}
}

func jsonString(s string) string {
	data, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func TestDiscoverCLIKeepsSeparatePackageLocations(t *testing.T) {
	home := t.TempDir()
	opts := testOptions(home)
	opts.moduleCandidates = []string{filepath.Join(home, "a", "cline"), filepath.Join(home, "b", "cline")}
	for i, dir := range opts.moduleCandidates {
		writeFile(t, filepath.Join(dir, "package.json"), fmt.Sprintf(`{"name":"cline","version":"3.0.%d"}`, i+73), 0o600)
	}
	// This shim is unrelated to either manifest and carries no version.
	path := filepath.Join(home, "bin", "cline")
	writeFile(t, path, "fixture", 0o600)
	opts.lookPath = func(string) (string, error) { return path, nil }
	rows, _ := discoverCLIInstall(&environment{opts: opts})
	if len(rows) != 3 || rows[0].ProductVersion != "3.0.73" || rows[1].ProductVersion != "3.0.74" || rows[0].AssetID == rows[1].AssetID || rows[2].ProductVersion != "" {
		t.Fatalf("installations: %+v", rows)
	}
}
