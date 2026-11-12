package qoder

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	qoderadapter "github.com/UzJu/Axivow/agent/internal/adapter/qoder"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverSettingsMCPPluginsSkills(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".qoder")
	settings := `{
	  // 注释不影响解析
	  "hooks": {"PreToolUse": [{"hooks": [{"type": "command", "command": "user.sh"}]}]},
	  "mcpServers": {
	    "files": {"type": "stdio", "command": "/usr/local/bin/files-mcp", "env": {"TOKEN": "sk-secret-value"}},
	    "remote": {"type": "http", "url": "https://mcp.example.com/path?token=abc"}
	  },
	  "enabledPlugins": {"demo-plugin": true}
	}`
	writeFile(t, filepath.Join(configDir, "settings.json"), settings)
	writeFile(t, filepath.Join(configDir, "skills", "review", "SKILL.md"), "# review\n")

	snapshot := Discover(context.Background(), Options{
		Home:      home,
		Variant:   qoderadapter.International,
		ConfigDir: configDir,
	})
	if snapshot.AgentProduct != "qoder" {
		t.Fatalf("agent_product = %q", snapshot.AgentProduct)
	}
	if !snapshot.Complete {
		t.Fatalf("快照应完整: %+v", snapshot)
	}
	var mcpCount, pluginCount, skillCount, hookCount int
	for _, asset := range snapshot.Assets {
		switch asset.AssetType {
		case "mcp_server":
			mcpCount++
			if strings.Contains(fmtMetadata(asset.Metadata), "sk-secret-value") {
				t.Fatalf("MCP 资产泄漏 env 值: %v", asset.Metadata)
			}
			if strings.Contains(fmtMetadata(asset.Metadata), "token=abc") {
				t.Fatalf("MCP 资产泄漏 URL query: %v", asset.Metadata)
			}
			if asset.SourceKey == "qoder:mcp:remote" && asset.Metadata["url_host"] != "mcp.example.com" {
				t.Fatalf("url_host = %v", asset.Metadata["url_host"])
			}
		case "plugin":
			pluginCount++
		case "skill":
			skillCount++
			if asset.ContentHash == "" {
				t.Fatalf("Skill 缺少内容指纹")
			}
		case "hook":
			hookCount++
			if asset.Metadata["hook_events"] != float64(1) {
				// JSON 解码为 float64 仅影响测试比较；重新读取结构化值。
				if n, ok := asset.Metadata["hook_events"].(int); !ok || n != 1 {
					t.Fatalf("hook_events = %v", asset.Metadata["hook_events"])
				}
			}
		case "agent":
			if asset.SourceKey != "qoder:install:cli" {
				t.Fatalf("install source key = %q", asset.SourceKey)
			}
		}
	}
	if mcpCount != 2 || pluginCount != 1 || skillCount != 1 || hookCount != 1 {
		t.Fatalf("资产数量 mcp=%d plugin=%d skill=%d hook=%d", mcpCount, pluginCount, skillCount, hookCount)
	}
}

func TestDiscoverMissingConfigIsCompleteEmpty(t *testing.T) {
	home := t.TempDir()
	snapshot := Discover(context.Background(), Options{
		Home:      home,
		Variant:   qoderadapter.CN,
		ConfigDir: filepath.Join(home, ".qoder-cn"),
	})
	if !snapshot.Complete {
		t.Fatalf("缺失配置应为完整空发现: %+v", snapshot)
	}
	if snapshot.AgentProduct != "qoder-cn" {
		t.Fatalf("agent_product = %q", snapshot.AgentProduct)
	}
}

func TestDiscoverMalformedSettingsIncomplete(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".qoder")
	writeFile(t, filepath.Join(configDir, "settings.json"), `{"hooks": [`)
	snapshot := Discover(context.Background(), Options{
		Home:      home,
		Variant:   qoderadapter.International,
		ConfigDir: configDir,
	})
	if snapshot.Complete {
		t.Fatal("损坏配置应使快照不完整")
	}
}

// TestDiscoverInstallUsesResolvedPath 验证版本探测使用先解析到的 CLI 路径：
// PATH 找不到时从注入的解析结果取得路径，并真实执行该二进制。
func TestDiscoverInstallUsesResolvedPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不支持 /bin/sh 测试脚本")
	}
	home := t.TempDir()
	path := filepath.Join(home, "vendor", "bin", "qoder")
	writeFile(t, path, "#!/bin/sh\necho \"Qoder 1.2.9\"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatalf("设置可执行权限: %v", err)
	}

	snapshot := Discover(context.Background(), Options{
		Home:    home,
		Variant: qoderadapter.International,
		lookPath: func(name string) (string, error) {
			if name == "qoder" {
				return path, nil
			}
			return "", exec.ErrNotFound
		},
		packageVersion: func(string) (string, string) {
			return "", "测试未提供 package.json"
		},
	})
	if !snapshot.Complete {
		t.Fatalf("已解析路径探测成功应 complete: %+v", snapshot)
	}
	install := findAssetBySourceKey(t, snapshot, "qoder:install:cli")
	if install.SourcePath != path {
		t.Fatalf("安装路径 = %q，期望 %q", install.SourcePath, path)
	}
	if install.ProductVersion != "1.2.9" {
		t.Fatalf("版本 = %q，期望从已解析路径取得 1.2.9", install.ProductVersion)
	}
	if install.Metadata["install_path"] != path || install.Metadata["surface"] != "cli" {
		t.Fatalf("安装元数据 = %+v", install.Metadata)
	}
}

// TestDiscoverReadsPackageVersionWithoutExecuting 模拟实机根因：qodercli 是
// Node bundle，PATH 无 node；版本应来自包内 package.json，不执行 CLI。
func TestDiscoverReadsPackageVersionWithoutExecuting(t *testing.T) {
	home := t.TempDir()
	pkgDir := filepath.Join(home, ".local", "lib", "node_modules", "@qoder-ai", "qodercli")
	bundle := filepath.Join(pkgDir, "bundle", "qodercli.js")
	writeFile(t, filepath.Join(pkgDir, "package.json"),
		`{"name":"@qoder-ai/qodercli","version":"1.1.81"}`)
	writeFile(t, bundle, "#!/usr/bin/env node\nprocess.exit(1)\n")
	if err := os.Chmod(bundle, 0o755); err != nil {
		t.Fatal(err)
	}

	snapshot := Discover(context.Background(), Options{
		Home:    home,
		Variant: qoderadapter.International,
		lookPath: func(name string) (string, error) {
			if name == "qodercli" {
				return bundle, nil
			}
			return "", exec.ErrNotFound
		},
		detectVersion: func(string) (string, string) {
			t.Fatal("package.json 可读时不应执行 Node CLI")
			return "", ""
		},
	})
	if !snapshot.Complete {
		t.Fatalf("包元数据提供版本时应 complete: %+v", snapshot)
	}
	install := findAssetBySourceKey(t, snapshot, "qoder:install:cli")
	if install.ProductVersion != "1.1.81" {
		t.Fatalf("版本 = %q，期望 package.json 的 1.1.81", install.ProductVersion)
	}
}

// TestDiscoverResolvesDispatcherToPackage 覆盖 ~/.qoder/entry/qoder 只是
// dispatcher 的实机布局：按变体包名找到 @qoder-ai/qodercli/package.json。
func TestDiscoverResolvesDispatcherToPackage(t *testing.T) {
	home := t.TempDir()
	pkgDir := filepath.Join(home, ".local", "lib", "node_modules", "@qoder-ai", "qodercli")
	writeFile(t, filepath.Join(pkgDir, "package.json"),
		`{"name":"@qoder-ai/qodercli","version":"1.1.81"}`)
	dispatcher := filepath.Join(home, ".qoder", "entry", "qoder")
	writeFile(t, dispatcher, "#!/usr/bin/env bash\nexit 127\n")
	if err := os.Chmod(dispatcher, 0o755); err != nil {
		t.Fatal(err)
	}

	snapshot := Discover(context.Background(), Options{
		Home:    home,
		Variant: qoderadapter.International,
		lookPath: func(string) (string, error) {
			return dispatcher, nil
		},
		detectVersion: func(string) (string, string) {
			t.Fatal("dispatcher 不应被执行")
			return "", ""
		},
	})
	if !snapshot.Complete {
		t.Fatalf("dispatcher 触发的包元数据解析应 complete: %+v", snapshot)
	}
	install := findAssetBySourceKey(t, snapshot, "qoder:install:cli")
	if install.ProductVersion != "1.1.81" {
		t.Fatalf("版本 = %q，期望从 qodercli 包取得 1.1.81", install.ProductVersion)
	}
}

func findAssetBySourceKey(t *testing.T, snapshot inventory.Snapshot, key string) inventory.Asset {
	t.Helper()
	for _, asset := range snapshot.Assets {
		if asset.SourceKey == key {
			return asset
		}
	}
	t.Fatalf("未找到 source_key=%q，现有资产: %+v", key, snapshot.Assets)
	return inventory.Asset{}
}

func TestDiscoverSkipsAxivowOnlySettings(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".qoder", "settings.json")
	if err := qoderadapter.InstallHooks(settings, qoderadapter.International, "/opt/axivow-agent", "/etc/axivow/agent.yaml", qoderadapter.HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	snapshot := Discover(context.Background(), Options{Home: home, Variant: qoderadapter.International})
	if len(snapshot.Assets) != 0 {
		t.Fatalf("只含 Axivow 自有 hook 的 settings.json 不应成为产品资产：%d 条", len(snapshot.Assets))
	}
	if !snapshot.Complete {
		t.Fatal("跳过 Axivow 自有文件属于完整扫描")
	}
}

func fmtMetadata(meta map[string]any) string {
	data, _ := json.Marshal(meta)
	return string(data)
}
