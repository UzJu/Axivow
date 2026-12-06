package cursor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("写入文件 %s: %v", path, err)
	}
}

func noInstall(t *testing.T) func(string) (string, error) {
	t.Helper()
	return func(string) (string, error) { return "", exec.ErrNotFound }
}

func findAsset(t *testing.T, snap inventory.Snapshot, assetType inventory.AssetType, key string) inventory.Asset {
	t.Helper()
	for _, a := range snap.Assets {
		if a.AssetType == assetType && a.SourceKey == key {
			return a
		}
	}
	var keys []string
	for _, a := range snap.Assets {
		keys = append(keys, string(a.AssetType)+":"+a.SourceKey)
	}
	t.Fatalf("缺少资产 %s:%s；现有：%v", assetType, key, keys)
	return inventory.Asset{}
}

func TestDiscoverUserAndProjectAssets(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()

	writeFile(t, filepath.Join(home, ".cursor", "hooks.json"), `{
  "version": 1,
  "hooks": {
    "preToolUse": [{"command": "/usr/local/bin/axivow-agent hook cursor --managed-by axivow", "type": "command"}],
    "sessionStart": [{"command": "echo hi", "type": "command"}]
  }
}`)
	writeFile(t, filepath.Join(home, ".cursor", "mcp.json"), `{
  "mcpServers": {
    "github": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-github", "--token", "ghp_supersecret"],
      "env": {"GITHUB_TOKEN": "ghp_supersecret"}
    },
    "remote": {
      "url": "https://mcp.example.test/sse?token=supersecret#frag",
      "headers": {"Authorization": "Bearer supersecret"}
    }
  }
}`)
	writeFile(t, filepath.Join(home, ".cursor", "extensions", "acme.tools-1.2.3", "package.json"), `{
  "name": "tools",
  "displayName": "Acme Tools",
  "publisher": "acme",
  "version": "1.2.3"
}`)
	writeFile(t, filepath.Join(ws, ".cursor", "rules", "style.mdc"), "---\ndescription: style\n---\n# Style\n")
	writeFile(t, filepath.Join(ws, ".cursor", "rules", "nested", "api.md"), "# API rules\n")
	writeFile(t, filepath.Join(ws, ".cursor", "mcp.json"), `{"mcpServers":{"local":{"command":"uvx","args":["example-server"]}}}`)
	writeFile(t, filepath.Join(ws, "AGENTS.md"), "# Project agents\n")

	snap := Discover(context.Background(), Options{Home: home, Workspaces: []string{ws}, lookPath: noInstall(t), systemPaths: []string{}, binDirs: []string{}})
	if snap.SourceScope != "cursor" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
	if !snap.Complete {
		t.Fatalf("正常扫描应 Complete，assets 含错误：%+v", snap.Assets)
	}
	if snap.ObservedAt.IsZero() {
		t.Fatal("ObservedAt 不能为零值")
	}
	for _, a := range snap.Assets {
		if !strings.HasPrefix(a.SourceScope, "cursor") {
			t.Fatalf("source_scope 缺少 cursor 前缀：%q", a.SourceScope)
		}
		if !strings.HasPrefix(a.SourceKey, "cursor:") {
			t.Fatalf("source_key 缺少 cursor: 前缀：%q", a.SourceKey)
		}
		if a.AssetID == "" || len(a.AssetID) != 32 {
			t.Fatalf("asset_id 应为 32 位十六进制：%q", a.AssetID)
		}
	}

	hooks := findAsset(t, snap, inventory.AssetHook, "cursor:hooks:hooks.json")
	if hooks.Metadata["event_count"] != 2 {
		t.Fatalf("hooks event_count = %v", hooks.Metadata["event_count"])
	}
	events, _ := hooks.Metadata["events"].([]string)
	if len(events) != 2 || events[0] != "preToolUse" || events[1] != "sessionStart" {
		t.Fatalf("hooks events = %v", events)
	}

	github := findAsset(t, snap, inventory.AssetMCPServer, "cursor:mcp:github")
	if keys, ok := github.Metadata["env_keys"].(map[string]bool); !ok || !keys["GITHUB_TOKEN"] {
		t.Fatalf("github env_keys = %v", github.Metadata["env_keys"])
	}
	remote := findAsset(t, snap, inventory.AssetMCPServer, "cursor:mcp:remote")
	if endpoint, _ := remote.Metadata["endpoint"].(string); endpoint != "https://mcp.example.test/sse" {
		t.Fatalf("remote endpoint = %q", endpoint)
	}
	// type 缺失时 URL 不能证明是 SSE 还是 streamable HTTP，只能记为 unknown。
	if transport, _ := remote.Metadata["transport"].(string); transport != "unknown" {
		t.Fatalf("remote transport = %q，want unknown", transport)
	}
	if transport, _ := github.Metadata["transport"].(string); transport != "stdio" {
		t.Fatalf("github transport = %q，want stdio", transport)
	}

	ext := findAsset(t, snap, inventory.AssetPlugin, "cursor:extension:acme.tools-1.2.3")
	if ext.Metadata["version"] != "1.2.3" || ext.Metadata["publisher"] != "acme" {
		t.Fatalf("extension metadata = %v", ext.Metadata)
	}

	fp := shortFingerprint(ws)
	rule := findAsset(t, snap, inventory.AssetPrompt, "cursor:rule:"+fp+"/style.mdc")
	if rule.Metadata["kind"] != "cursor_rule" {
		t.Fatalf("rule metadata = %v", rule.Metadata)
	}
	findAsset(t, snap, inventory.AssetPrompt, "cursor:rule:"+fp+"/nested/api.md")
	findAsset(t, snap, inventory.AssetPrompt, "cursor:agents:"+fp+"/AGENTS.md")
	findAsset(t, snap, inventory.AssetMCPServer, "cursor:mcp:"+fp+"/local")

	encoded, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("序列化快照: %v", err)
	}
	for _, secret := range []string{"ghp_supersecret", "Bearer supersecret", "supersecret#frag", "token=supersecret"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("快照泄露凭证或 URL 敏感部分：%q", secret)
		}
	}
	if strings.Contains(string(encoded), "content_uploaded\":true") {
		t.Fatal("Cursor 发现不得上传规则或指令正文")
	}
}

func TestDiscoverBrokenConfigsAreIncomplete(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".cursor", "hooks.json"), `{"version":1,`)
	writeFile(t, filepath.Join(home, ".cursor", "mcp.json"), `[not an object]`)

	snap := Discover(context.Background(), Options{Home: home, lookPath: noInstall(t), systemPaths: []string{}, binDirs: []string{}})
	if snap.Complete {
		t.Fatal("配置存在但无法解析时扫描不应 Complete")
	}
	hooks := findAsset(t, snap, inventory.AssetHook, "cursor:hooks:hooks.json")
	if hooks.PermissionState != inventory.PermissionUnsupported || hooks.Confidence != 0.5 {
		t.Fatalf("hooks asset = %+v", hooks)
	}
	mcp := findAsset(t, snap, inventory.AssetMCPServer, "cursor:mcp-config")
	if mcp.PermissionState != inventory.PermissionUnsupported || mcp.Confidence != 0.5 {
		t.Fatalf("mcp config asset = %+v", mcp)
	}
}

func TestDiscoverExtensionWithoutManifestIsIncomplete(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".cursor", "extensions", "broken.ext-0.0.1"), 0o755); err != nil {
		t.Fatalf("创建扩展目录: %v", err)
	}

	snap := Discover(context.Background(), Options{Home: home, lookPath: noInstall(t), systemPaths: []string{}, binDirs: []string{}})
	if snap.Complete {
		t.Fatal("扩展缺少清单时扫描不应 Complete")
	}
	ext := findAsset(t, snap, inventory.AssetPlugin, "cursor:extension:broken.ext-0.0.1")
	if ext.PermissionState != inventory.PermissionUnsupported {
		t.Fatalf("extension asset = %+v", ext)
	}
}

func TestDiscoverEmptyHomeIsComplete(t *testing.T) {
	home := t.TempDir()
	snap := Discover(context.Background(), Options{Home: home, lookPath: noInstall(t), systemPaths: []string{}, binDirs: []string{}})
	if !snap.Complete {
		t.Fatal("空 home 属于成功的空发现")
	}
	if len(snap.Assets) != 0 {
		t.Fatalf("空 home 不应产生资产：%+v", snap.Assets)
	}
}

// TestDiscoverInstallVersionOutcomes 覆盖 runVersion 注入缝的三条路径；
// 全程不执行真实 cursor-agent。
func TestDiscoverInstallVersionOutcomes(t *testing.T) {
	home := t.TempDir()
	fakeBinary := filepath.Join(t.TempDir(), "cursor-agent")
	base := func(run func(context.Context, string) ([]byte, error)) Options {
		return Options{
			Home:        home,
			lookPath:    func(string) (string, error) { return fakeBinary, nil },
			runVersion:  run,
			systemPaths: []string{},
			binDirs:     []string{},
		}
	}

	t.Run("parsed version", func(t *testing.T) {
		snap := Discover(context.Background(), base(func(context.Context, string) ([]byte, error) {
			return []byte("cursor-agent 1.7.3\n"), nil
		}))
		if !snap.Complete {
			t.Fatal("成功解析版本时扫描应 Complete")
		}
		a := findAsset(t, snap, inventory.AssetAgent, "cursor:install:cli")
		if a.ProductVersion != "1.7.3" {
			t.Fatalf("ProductVersion = %q", a.ProductVersion)
		}
	})

	t.Run("version error", func(t *testing.T) {
		snap := Discover(context.Background(), base(func(context.Context, string) ([]byte, error) {
			return nil, errors.New("boom")
		}))
		if snap.Complete {
			t.Fatal("执行版本命令失败时扫描不应 Complete")
		}
		a := findAsset(t, snap, inventory.AssetAgent, "cursor:install:cli")
		if _, ok := a.Metadata["version_error"]; !ok {
			t.Fatalf("缺少 version_error：%v", a.Metadata)
		}
	})

	t.Run("unparsed version", func(t *testing.T) {
		snap := Discover(context.Background(), base(func(context.Context, string) ([]byte, error) {
			return []byte("\n"), nil
		}))
		if snap.Complete {
			t.Fatal("版本输出为空时扫描不应 Complete")
		}
		a := findAsset(t, snap, inventory.AssetAgent, "cursor:install:cli")
		if a.Metadata["version_unparsed"] != true {
			t.Fatalf("缺少 version_unparsed：%v", a.Metadata)
		}
	})
}

// TestResolveCursorBinaryFindsWindowsNPMShim 用合成 home 验证 Windows 全局 npm
// 安装：守护进程 PATH 不含 %APPDATA%\npm，但 cursor-agent.cmd 必须仍被发现。
func TestResolveCursorBinaryFindsWindowsNPMShim(t *testing.T) {
	home := t.TempDir()
	shim := filepath.Join(home, "AppData", "Roaming", "npm", "cursor-agent.cmd")
	if err := os.MkdirAll(filepath.Dir(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shim, []byte("@echo off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := resolveCursorBinary(home, noInstall(t), nil, []string{}, "windows")
	if err != nil || path != shim {
		t.Fatalf("path = %q err = %v，期望 %q", path, err, shim)
	}
}

// TestResolveCursorBinaryPrefersProductBinOverSystemPaths 证明产品专属
// ~/.cursor/bin 优先于通用 bin 目录与显式 systemPaths，即使两者都存在候选。
func TestResolveCursorBinaryPrefersProductBinOverSystemPaths(t *testing.T) {
	home := t.TempDir()
	productBin := filepath.Join(home, ".cursor", "bin", "cursor-agent")
	systemDir := t.TempDir()
	genericBin := filepath.Join(systemDir, "cursor-agent")
	for _, path := range []string{productBin, genericBin} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path, err := resolveCursorBinary(home, noInstall(t), []string{systemDir}, []string{genericBin}, runtime.GOOS)
	if err != nil || path != productBin {
		t.Fatalf("path = %q err = %v，期望 %q", path, err, productBin)
	}
}
