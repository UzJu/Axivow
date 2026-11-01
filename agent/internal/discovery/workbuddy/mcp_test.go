package workbuddy

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestMCPRecordsKeysNotValues(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	writeFixture(t, filepath.Join(home, ".workbuddy", "mcp.json"), `{
  "mcpServers": {
    "local": {
      "type": "stdio",
      "command": "npx",
      "args": ["-y", "server", "--token", "mcp-args-secret"],
      "env": {"API_KEY": "mcp-env-secret", "SAFE": "1"},
      "headers": {"Authorization": "Bearer mcp-header-secret"}
    },
    "remote": {
      "url": "https://mcp.example.com/sse?token=mcp-query-secret"
    }
  }
}`)
	writeFixture(t, filepath.Join(ws, ".workbuddy", "mcp.json"), `{
  "mcpServers": {"project": {"command": "node", "args": ["server.js"]}}
}`)

	snap := Discover(context.Background(), testOptions(home, ws))
	if !snap.Complete {
		t.Fatal("合法 MCP 配置不应使快照不完整")
	}

	local := findAsset(t, snap, inventory.AssetMCPServer, "workbuddy:mcp:local")
	if local.Metadata["transport"] != "stdio" || local.Metadata["command"] != "npx" {
		t.Fatalf("MCP 元数据错误: %+v", local.Metadata)
	}
	if local.Metadata["args_present"] != true || local.Metadata["arg_count"] != 4 {
		t.Fatalf("args 存在性错误: %+v", local.Metadata)
	}
	envKeys, _ := local.Metadata["env_keys"].(map[string]bool)
	if !envKeys["API_KEY"] || !envKeys["SAFE"] {
		t.Fatalf("env 键名未记录: %+v", local.Metadata["env_keys"])
	}
	headerKeys, _ := local.Metadata["header_keys"].(map[string]bool)
	if !headerKeys["Authorization"] {
		t.Fatalf("header 键名未记录: %+v", local.Metadata["header_keys"])
	}

	remote := findAsset(t, snap, inventory.AssetMCPServer, "workbuddy:mcp:remote")
	if remote.Metadata["endpoint"] != "https://mcp.example.com/sse" {
		t.Fatalf("MCP 端点未归一化: %+v", remote.Metadata["endpoint"])
	}
	if remote.Metadata["transport"] != "http" {
		t.Fatalf("remote transport = %+v", remote.Metadata["transport"])
	}
	if _, ok := findAssetOptional(snap, inventory.AssetMCPServer, "workbuddy:mcp:project"); !ok {
		t.Fatal("项目 .workbuddy/mcp.json 未被发现")
	}

	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"mcp-args-secret", "mcp-env-secret", "mcp-header-secret", "mcp-query-secret"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("MCP 资产泄漏了值 %q", secret)
		}
	}
}

func TestMCPBrokenConfigMarksIncomplete(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".workbuddy", ".mcp.json"), `{"mcpServers":`)
	snap := Discover(context.Background(), testOptions(home))
	if snap.Complete {
		t.Fatal("无法解析的 MCP 配置应使快照不完整")
	}
	broken := findAsset(t, snap, inventory.AssetMCPServer, "workbuddy:mcp-config")
	if broken.PermissionState != inventory.PermissionUnsupported {
		t.Fatalf("broken MCP permission_state = %s", broken.PermissionState)
	}
}

func findAssetOptional(snapshot inventory.Snapshot, assetType inventory.AssetType, sourceKey string) (inventory.Asset, bool) {
	for _, a := range snapshot.Assets {
		if a.AssetType == assetType && a.SourceKey == sourceKey {
			return a, true
		}
	}
	return inventory.Asset{}, false
}
