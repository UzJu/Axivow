package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// TestMCPUserServersFollowConfigDir 验证 CLAUDE_CONFIG_DIR 自定义配置目录时，
// 用户级 MCP server 从该目录下的 .claude.json 读取（Claude Code 会随配置目录
// 移动 .claude.json），而不是固定的 ~/.claude.json。
func TestMCPUserServersFollowConfigDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	configDir := filepath.Join(home, "custom-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	writeFixture(t, filepath.Join(configDir, ".claude.json"), `{
  "mcpServers": {"srv": {"type": "stdio", "command": "npx"}}
}`)

	snapshot := Discover(context.Background(), testOptions(home))
	server := findAsset(t, snapshot, inventory.AssetMCPServer, "mcp:srv")
	if got := filepath.Dir(server.SourcePath); got != configDir {
		t.Fatalf("MCP 来源目录 = %q，期望自定义配置目录 %q", got, configDir)
	}
}

// TestMCPArgsRedaction 验证 MCP 启动参数中的凭证被脱敏，env/header 只记录键名。
func TestMCPArgsRedaction(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".claude.json"), `{
  "mcpServers": {
    "srv": {
      "type": "stdio",
      "command": "npx",
      "args": ["--token", "secret-arg-token", "--api-key=secret-eq-key", "-k", "secret-k",
               "--header", "Authorization: Bearer secret-bearer", "API_KEY=secret-inline", "--verbose"],
      "env": {"SERVICE_TOKEN": "secret-env-value"},
      "headers": {"X-Api-Key": "secret-header-value"}
    }
  }
}`)

	snapshot := Discover(context.Background(), testOptions(home))
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, secret := range []string{"secret-arg-token", "secret-eq-key", "secret-k", "secret-bearer", "secret-inline", "secret-env-value", "secret-header-value"} {
		if strings.Contains(text, secret) {
			t.Fatalf("MCP 资产泄漏了凭证值 %q", secret)
		}
	}

	server := findAsset(t, snapshot, inventory.AssetMCPServer, "mcp:srv")
	args, ok := server.Metadata["args"].([]string)
	if !ok {
		t.Fatalf("args 类型异常：%#v", server.Metadata["args"])
	}
	redactedCount := 0
	for _, arg := range args {
		if strings.Contains(arg, "[已脱敏]") {
			redactedCount++
		}
	}
	if redactedCount < 5 {
		t.Fatalf("脱敏参数数量 = %d，args = %#v", redactedCount, args)
	}
	if server.Metadata["args_redacted"] != true {
		t.Fatal("应标记 args_redacted")
	}
	// env/header 只记录键名与存在性。
	envKeys, ok := server.Metadata["env_keys"].(map[string]bool)
	if !ok || !envKeys["SERVICE_TOKEN"] {
		t.Fatalf("env_keys = %#v", server.Metadata["env_keys"])
	}
	headerKeys, ok := server.Metadata["header_keys"].(map[string]bool)
	if !ok || !headerKeys["X-Api-Key"] {
		t.Fatalf("header_keys = %#v", server.Metadata["header_keys"])
	}
}

// TestMCPLocalScopeServersDiscovered 验证 Claude Code local scope
// （~/.claude.json 的 projects["<路径>"].mcpServers）被单独发现，且不泄漏
// 参数中的凭证。只读顶层 mcpServers 会让这类 server 完全不可见。
func TestMCPLocalScopeServersDiscovered(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project := filepath.Join(home, "work", "demo-project")
	config := fmt.Sprintf(`{
  "mcpServers": {"user-srv": {"type": "stdio", "command": "npx"}},
  "projects": {
    %q: {"mcpServers": {"local-srv": {"type": "stdio", "command": "npx", "args": ["--token", "secret-local-arg"]}}},
    %q: {"history": []}
  }
}`, project, filepath.Join(home, "other"))
	writeFixture(t, filepath.Join(home, ".claude.json"), config)

	snapshot := Discover(context.Background(), testOptions(home))
	var local *inventory.Asset
	for i := range snapshot.Assets {
		asset := &snapshot.Assets[i]
		if asset.AssetType != inventory.AssetMCPServer {
			continue
		}
		if asset.SourceScope == scopedScope("local-mcp", project) && asset.Metadata["name"] == "local-srv" {
			local = asset
		}
	}
	if local == nil {
		t.Fatalf("未发现 local scope MCP server：%+v", snapshot.Assets)
	}
	if got := local.Metadata["project_root"]; got != project {
		t.Fatalf("project_root = %#v，期望 %q", got, project)
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret-local-arg") {
		t.Fatal("local scope MCP 资产泄漏了凭证参数")
	}
}
