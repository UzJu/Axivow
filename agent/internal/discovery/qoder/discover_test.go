package qoder

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	qoderadapter "github.com/UzJu/Axivow/agent/internal/adapter/qoder"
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

func fmtMetadata(meta map[string]any) string {
	data, _ := json.Marshal(meta)
	return string(data)
}
