package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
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

// testOptions 返回不依赖真实环境与真实 claude 可执行文件的发现选项。
func testOptions(home string, workspaces ...string) Options {
	return Options{
		Home:       home,
		Workspaces: workspaces,
		lookPath: func(string) (string, error) {
			return "", exec.ErrNotFound
		},
		runVersion: func(context.Context, string) ([]byte, error) {
			return nil, errors.New("测试不应执行版本命令")
		},
		lookupEnv: func(string) (string, bool) {
			return "", false
		},
		surfaceProbes: []surfaceProbe{},
	}
}

func findAssets(snapshot inventory.Snapshot, assetType inventory.AssetType) []inventory.Asset {
	var out []inventory.Asset
	for _, a := range snapshot.Assets {
		if a.AssetType == assetType {
			out = append(out, a)
		}
	}
	return out
}

func findAsset(t *testing.T, snapshot inventory.Snapshot, assetType inventory.AssetType, sourceKey string) inventory.Asset {
	t.Helper()
	for _, a := range snapshot.Assets {
		if a.AssetType == assetType && a.SourceKey == sourceKey {
			return a
		}
	}
	t.Fatalf("未找到资产 %s/%s", assetType, sourceKey)
	return inventory.Asset{}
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

	snapshot := Discover(context.Background(), testOptions(home, ws))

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
	for _, typ := range []inventory.AssetType{
		inventory.AssetHook, inventory.AssetPlugin, inventory.AssetModelEndpoint,
		inventory.AssetMCPServer, inventory.AssetSkill, inventory.AssetPrompt,
	} {
		if len(findAssets(snapshot, typ)) == 0 {
			t.Errorf("未发现资产类型 %s", typ)
		}
	}
}

// TestDiscoveryCompletePerSource 验证解析失败会使扫描不完整，并产生可解释资产。
func TestDiscoveryCompletePerSource(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".claude", "settings.json"), `{invalid json`)
	writeFixture(t, filepath.Join(home, ".claude.json"), `{"mcpServers":`)

	snapshot := Discover(context.Background(), testOptions(home))
	if snapshot.Complete {
		t.Fatal("settings/MCP 解析失败时不应标记 complete")
	}
	broken := findAsset(t, snapshot, inventory.AssetMCPServer, "mcp-config")
	if broken.PermissionState != inventory.PermissionUnsupported {
		t.Fatalf("损坏的 MCP 配置 permission_state = %s", broken.PermissionState)
	}
	if _, ok := broken.Metadata["reason"]; !ok {
		t.Fatal("损坏的 MCP 配置应附带原因")
	}
}

// TestDiscoveryPermissionDeniedIsIncomplete 验证文件存在但不可读时不算成功。
func TestDiscoveryPermissionDeniedIsIncomplete(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受文件权限限制，跳过")
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows chmod 不提供 Unix 不可读文件语义")
	}
	home := t.TempDir()
	path := filepath.Join(home, ".claude", "settings.json")
	writeFixture(t, path, `{}`)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	snapshot := Discover(context.Background(), testOptions(home))
	if snapshot.Complete {
		t.Fatal("settings 不可读时不应标记 complete")
	}
}

// TestDiscoverMultiHomeNoIDCollision 验证以 root 扫描多个用户 home 时，
// 用户级资产 ID 互不冲突。
func TestDiscoverMultiHomeNoIDCollision(t *testing.T) {
	homes := []string{t.TempDir(), t.TempDir()}
	for _, home := range homes {
		writeFixture(t, filepath.Join(home, ".claude", "settings.json"), `{
  "hooks": {"PreToolUse": []},
  "enabledPlugins": {"demo": true},
  "env": {"ANTHROPIC_BASE_URL": "https://api.example.com/v1"},
  "model": "claude-sonnet-4-5"
}`)
		writeFixture(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"srv":{"type":"stdio","command":"node"}}}`)
		writeFixture(t, filepath.Join(home, ".claude", "skills", "shared", "SKILL.md"), "# Shared\n")
		writeFixture(t, filepath.Join(home, ".claude", "CLAUDE.md"), "# User\n")
		writeFixture(t, filepath.Join(home, ".claude", "commands", "run.md"), "# Run\n")
		writeFixture(t, filepath.Join(home, ".claude", "plugins", "demo", ".claude-plugin", "plugin.json"), `{"name":"demo","version":"1.0.0"}`)
	}

	ids := make(map[string]bool)
	for i, home := range homes {
		snapshot := Discover(context.Background(), testOptions(home))
		for _, a := range snapshot.Assets {
			if ids[a.AssetID] {
				t.Fatalf("home %d 的用户级资产 ID %s（%s/%s）与其他 home 冲突", i, a.AssetID, a.SourceScope, a.SourceKey)
			}
			ids[a.AssetID] = true
		}
	}
}

// TestDiscoverMultiWorkspaceNoCollision 验证同一快照内多个工作区的项目资产互不冲突。
func TestDiscoverMultiWorkspaceNoCollision(t *testing.T) {
	home := t.TempDir()
	workspaces := []string{t.TempDir(), t.TempDir()}
	for _, ws := range workspaces {
		writeFixture(t, filepath.Join(ws, ".claude", "settings.json"), `{"hooks":{"PreToolUse":[]}}`)
		writeFixture(t, filepath.Join(ws, ".mcp.json"), `{"mcpServers":{"srv":{"type":"stdio","command":"node"}}}`)
		writeFixture(t, filepath.Join(ws, ".claude", "skills", "shared", "SKILL.md"), "# Shared\n")
		writeFixture(t, filepath.Join(ws, "CLAUDE.md"), "# Workspace\n")
		writeFixture(t, filepath.Join(ws, "CLAUDE.local.md"), "# Local\n")
	}

	snapshot := Discover(context.Background(), testOptions(home, workspaces...))
	seen := map[string]string{}
	for _, a := range snapshot.Assets {
		if previous, ok := seen[a.AssetID]; ok {
			t.Fatalf("资产 ID %s 重复：%q 与 %q", a.AssetID, previous, a.SourceKey)
		}
		seen[a.AssetID] = a.SourceKey
	}
}

// TestDedupeSameSkillDirectory 验证同一 Skill 目录只保留一个资产。
func TestDedupeSameSkillDirectory(t *testing.T) {
	skillPath := filepath.Join(t.TempDir(), "skill", "SKILL.md")
	first := newAsset(inventory.AssetSkill, "user-skills:/a", "skill:one")
	first.SourcePath = skillPath
	first.ContentHash = "hash"
	second := newAsset(inventory.AssetSkill, "project-skills:/b", "skill:two")
	second.SourcePath = skillPath
	second.PermissionState = inventory.PermissionDenied

	got := dedupeAssets([]inventory.Asset{first, second})
	if len(got) != 1 {
		t.Fatalf("同一 Skill 目录去重后剩余 %d 个资产", len(got))
	}
	if got[0].ContentHash != "hash" {
		t.Fatal("去重应保留已有内容哈希")
	}
}

// TestDiscoveryDeterministicOrder 验证相同输入产生稳定的资产 ID 与顺序。
func TestDiscoveryDeterministicOrder(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	writeFixture(t, filepath.Join(home, ".claude", "settings.json"), `{"hooks":{"PreToolUse":[],"Stop":[]}}`)
	writeFixture(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"b":{},"a":{}}}`)
	writeFixture(t, filepath.Join(home, ".claude", "skills", "s", "SKILL.md"), "# S\n")
	writeFixture(t, filepath.Join(ws, "CLAUDE.md"), "# W\n")

	type identity struct {
		Type  inventory.AssetType
		Scope string
		Key   string
		ID    string
	}
	collect := func() []identity {
		snapshot := Discover(context.Background(), testOptions(home, ws))
		out := make([]identity, 0, len(snapshot.Assets))
		for _, a := range snapshot.Assets {
			out = append(out, identity{a.AssetType, a.SourceScope, a.SourceKey, a.AssetID})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		return out
	}
	if !reflect.DeepEqual(collect(), collect()) {
		t.Fatal("两次发现的资产 ID 或顺序不一致")
	}
}
