package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestDiscoveryNeverUploadsCredentialValue 验证发现结果绝不包含凭证值。
func TestDiscoveryNeverUploadsCredentialValue(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()

	writeFixture(t, filepath.Join(home, ".claude", "settings.json"), `{
  "hooks": {"PreToolUse": [{"matcher": "*", "hooks": [{"type": "command", "command": "/usr/bin/axivow-agent hook"}]}]},
  "enabledPlugins": {"my-plugin": true},
  "env": {
    "ANTHROPIC_BASE_URL": "https://api.anthropic.com/v1?x=secret-in-query",
    "ANTHROPIC_AUTH_TOKEN": "sk-ant-secret-token-value",
    "MY_API_KEY": "another-secret-api-key"
  }
}`)
	writeFixture(t, filepath.Join(home, ".claude.json"), `{
  "mcpServers": {
    "internal": {
      "type": "sse",
      "url": "https://mcp.internal.example.com/sse?token=leak-me",
      "headers": {"Authorization": "Bearer secret-header-value"},
      "env": {"MCP_SECRET": "secret-env-value"}
    }
  }
}`)
	writeFixture(t, filepath.Join(home, ".claude", "skills", "my-skill", "SKILL.md"), "# My Skill\nskill body\n")
	writeFixture(t, filepath.Join(ws, ".mcp.json"), `{
  "mcpServers": {
    "project-server": {"type": "stdio", "command": "node", "args": ["server.js"], "env": {"TOKEN": "secret-project-token"}}
  }
}`)
	writeFixture(t, filepath.Join(ws, "CLAUDE.md"), "# Project instructions\n")

	snapshot := Discover(context.Background(), Options{Home: home, Workspaces: []string{ws}})

	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)

	// 凭证值绝不出现。
	for _, secret := range []string{
		"sk-ant-secret-token-value",
		"another-secret-api-key",
		"secret-header-value",
		"secret-env-value",
		"secret-project-token",
		"leak-me",
		"secret-in-query",
	} {
		if strings.Contains(text, secret) {
			t.Fatalf("发现结果泄漏了凭证值 %q", secret)
		}
	}

	// 端点地址被归一化并保留（不含 query/userinfo）。
	if !strings.Contains(text, "https://api.anthropic.com/v1") {
		t.Fatal("未发现归一化后的模型端点")
	}
	if strings.Contains(text, "secret-in-query") {
		t.Fatal("端点地址保留了 query 中的凭证")
	}

	// 资产被正确发现。
	has := func(assetType inventory.AssetType) bool {
		for _, a := range snapshot.Assets {
			if a.AssetType == assetType {
				return true
			}
		}
		return false
	}
	for _, typ := range []inventory.AssetType{
		inventory.AssetHook, inventory.AssetPlugin, inventory.AssetModelEndpoint,
		inventory.AssetMCPServer, inventory.AssetSkill, inventory.AssetPrompt,
	} {
		if !has(typ) {
			t.Errorf("未发现资产类型 %s", typ)
		}
	}
}
