package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestDiscoverMCPCollectsDesktopConfig(t *testing.T) {
	home := t.TempDir()
	path := DesktopMCPConfigPath(home)
	if path == "" {
		t.Fatal("DesktopMCPConfigPath 为空")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	config := `{"mcpServers":{"desktop-tools":{"command":"npx","args":["-y","desktop-mcp"],"env":{"DESKTOP_TOKEN":"desktop-secret-value"}}}}`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	assets, ok := discoverMCP(Options{Home: home})
	if !ok {
		t.Fatal("读取 Desktop MCP 配置不应标记覆盖缺口")
	}
	var found inventory.Asset
	for _, asset := range assets {
		if asset.SourcePath == path {
			found = asset
			break
		}
	}
	if found.AssetType != inventory.AssetMCPServer {
		t.Fatalf("未找到 Desktop MCP 资产: %+v", assets)
	}
	if !strings.HasPrefix(found.SourceScope, "desktop-mcp:") {
		t.Fatalf("source_scope = %q", found.SourceScope)
	}
	if found.Metadata["source"] != "desktop-config" {
		t.Fatalf("source = %v", found.Metadata["source"])
	}
	keys, _ := found.Metadata["env_keys"].(map[string]bool)
	if len(keys) != 1 || !keys["DESKTOP_TOKEN"] {
		t.Fatalf("env_keys = %v", found.Metadata["env_keys"])
	}
	data, err := json.Marshal(found)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "desktop-secret-value") {
		t.Fatal("Desktop MCP 资产泄漏凭证值")
	}
}

func TestDiscoverDesktopInstallVersion(t *testing.T) {
	home := t.TempDir()
	bundle := filepath.Join(home, "Applications", "Claude.app")
	infoPath := filepath.Join(bundle, "Contents", "Info.plist")
	if err := os.MkdirAll(filepath.Dir(infoPath), 0o700); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleShortVersionString</key><string>18.0.0</string>
</dict></plist>`
	if err := os.WriteFile(infoPath, []byte(plist), 0o600); err != nil {
		t.Fatal(err)
	}
	runtimeBinary := filepath.Join(home, "Library", "Application Support", "Claude-3p", "claude-code", "2.1.300", "hash", "claude.app", "Contents", "MacOS", "claude")
	if err := os.MkdirAll(filepath.Dir(runtimeBinary), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtimeBinary, []byte("binary"), 0o600); err != nil {
		t.Fatal(err)
	}

	snapshot := Discover(context.Background(), Options{
		Home:           home,
		lookPath:       func(string) (string, error) { return "", exec.ErrNotFound },
		lookupEnv:      func(string) (string, bool) { return "", false },
		surfaceProbes:  []surfaceProbe{{Surface: "desktop", Patterns: []string{bundle}}},
		jetbrainsRoots: []string{filepath.Join(home, "no-jetbrains")},
	})
	desktop := findAsset(t, snapshot, inventory.AssetAgent, "claude:desktop")
	if desktop.ProductVersion != "2.1.300" {
		t.Fatalf("Desktop 引擎版本 = %q", desktop.ProductVersion)
	}
	if desktop.Metadata["version_source"] != "runtime_dir" {
		t.Fatalf("version_source = %v", desktop.Metadata["version_source"])
	}
	if desktop.Metadata["app_version"] != "18.0.0" {
		t.Fatalf("app_version = %v", desktop.Metadata["app_version"])
	}
}
