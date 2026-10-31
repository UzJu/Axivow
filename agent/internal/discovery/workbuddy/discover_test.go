package workbuddy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func testOptions(home string, workspaces ...string) Options {
	return Options{
		Home:       home,
		Workspaces: workspaces,
		// 空切片表示测试不扫描宿主真实安装。
		installGlobs: []string{},
		// 隔离宿主的 WorkBuddy 环境变量，避免影响发现结果。
		getenv: func(string) string { return "" },
	}
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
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

func TestDiscoverMissingProductIsCompleteAndEmpty(t *testing.T) {
	home := t.TempDir()
	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("missing product must be complete with no assets")
	}
	if len(snap.Assets) != 0 {
		t.Fatalf("unexpected assets: %+v", snap.Assets)
	}
	if snap.SourceScope != "workbuddy" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
}

func TestDiscoverUnreadableSettingsMarksIncomplete(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	writeFixture(t, filepath.Join(root, "settings.json"), `{not json`)
	snap := Discover(context.Background(), testOptions(home))
	if snap.Complete {
		t.Fatal("unparseable settings must mark snapshot incomplete")
	}
	broken := findAsset(t, snap, inventory.AssetAgent, "workbuddy:settings")
	if broken.PermissionState != inventory.PermissionUnsupported {
		t.Fatalf("broken settings permission_state = %s", broken.PermissionState)
	}
	if _, ok := broken.Metadata["reason"]; !ok {
		t.Fatal("broken settings should carry a reason")
	}
}

func TestDiscoveryNeverLeaksCredentialValue(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	root := filepath.Join(home, ".workbuddy")

	writeFixture(t, filepath.Join(root, "settings.json"), `{
  "permissions": {
    "defaultMode": "default",
    "deny": ["Bash(curl --token hook-secret-rule)"],
    "ask": ["Edit(*)"],
    "allow": ["Read(*)"]
  },
  "sandbox": {"enabled": true},
  "disableAllHooks": false,
  "allowUntrustedFrontmatterHooks": false,
  "enabledPlugins": {"alpha@market": true},
  "env": {"WORKBUDDY_API_KEY": "secret-env-value"},
  "hooks": {
    "PreToolUse": [{"matcher": "*", "hooks": [{"type": "command", "command": "/usr/bin/tool --api-key hook-secret-command"}]}]
  }
}`)
	writeFixture(t, filepath.Join(root, "mcp.json"), `{
  "mcpServers": {
    "internal": {
      "type": "sse",
      "url": "https://mcp.example.com/sse?token=secret-mcp-query",
      "headers": {"Authorization": "Bearer secret-header-value"},
      "env": {"MCP_SECRET": "secret-env-mcp"},
      "args": ["--token", "secret-args"]
    }
  }
}`)
	writeFixture(t, filepath.Join(root, "models.json"), `{
  "models": [{"name": "demo-model", "base_url": "https://llm.example.com/v1?key=secret-model-query", "api_key": "secret-api-key"}]
}`)
	writeFixture(t, filepath.Join(root, "config.yaml"), "model: demo\napi_key: secret-yaml-value\n")
	writeFixture(t, filepath.Join(root, "skills", "demo", "SKILL.md"), "---\nname: demo\ndescription: demo skill\n---\nbody\n")
	writeFixture(t, filepath.Join(root, "plugins", "installed_plugins.json"), `{"plugins":{"alpha@market":{"version":"1.0.0"}}}`)
	writeFixture(t, filepath.Join(root, "marketplaces", "market", "alpha", "plugin.json"), `{"name":"alpha","version":"1.0.0","hooks":{}}`)
	writeFixture(t, filepath.Join(root, "SOUL.md"), "secret-soul-body\n")
	writeFixture(t, filepath.Join(ws, ".codebuddy", "CODEBUDDY.md"), "# Project instructions\n")
	writeFixture(t, filepath.Join(ws, ".codebuddy", "rules", "rule.md"), "# Rule\n")

	snap := Discover(context.Background(), testOptions(home, ws))
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)

	for _, secret := range []string{
		"hook-secret-rule",
		"hook-secret-command",
		"secret-env-value",
		"secret-mcp-query",
		"secret-header-value",
		"secret-env-mcp",
		"secret-args",
		"secret-model-query",
		"secret-api-key",
		"secret-yaml-value",
		"secret-soul-body",
	} {
		if strings.Contains(text, secret) {
			t.Fatalf("发现结果泄漏了凭证或正文 %q: %s", secret, text)
		}
	}
	if !strings.Contains(text, "https://mcp.example.com/sse") {
		t.Fatal("未保留归一化后的 MCP 端点")
	}
	if !strings.Contains(text, "https://llm.example.com/v1") {
		t.Fatal("未保留归一化后的模型端点")
	}
	if !strings.Contains(text, "demo-model") {
		t.Fatal("未发现模型名")
	}

	for _, assetType := range []inventory.AssetType{
		inventory.AssetAgent, inventory.AssetHook, inventory.AssetMCPServer,
		inventory.AssetModelEndpoint, inventory.AssetSkill, inventory.AssetPlugin,
		inventory.AssetPrompt,
	} {
		if len(findAssets(snap, assetType)) == 0 {
			t.Errorf("未发现资产类型 %s", assetType)
		}
	}
}

func TestDiscoveryDeterministicOrder(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	writeFixture(t, filepath.Join(root, "settings.json"), `{"hooks":{"PreToolUse":[],"Stop":[]},"enabledPlugins":{"b":true,"a":true}}`)
	writeFixture(t, filepath.Join(root, "mcp.json"), `{"mcpServers":{"b":{},"a":{}}}`)
	writeFixture(t, filepath.Join(root, "skills", "s", "SKILL.md"), "# S\n")
	writeFixture(t, filepath.Join(ws, "CODEBUDDY.md"), "# W\n")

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
		return out
	}
	first := collect()
	second := collect()
	if !reflect.DeepEqual(first, second) {
		t.Fatal("两次发现的资产 ID 或顺序不一致")
	}
	less := func(a, b identity) bool {
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.Scope != b.Scope {
			return a.Scope < b.Scope
		}
		if a.Key != b.Key {
			return a.Key < b.Key
		}
		return a.ID < b.ID
	}
	for i := 1; i < len(first); i++ {
		if less(first[i], first[i-1]) {
			t.Fatalf("资产顺序未按 AssetType/SourceScope/SourceKey/AssetID 排序：%+v 在 %+v 之前", first[i], first[i-1])
		}
	}
}

func TestDiscoverMultiHomeNoIDCollision(t *testing.T) {
	homes := []string{t.TempDir(), t.TempDir()}
	for _, home := range homes {
		root := filepath.Join(home, ".workbuddy")
		writeFixture(t, filepath.Join(root, "settings.json"), `{"enabledPlugins":{"demo":true}}`)
		writeFixture(t, filepath.Join(root, "mcp.json"), `{"mcpServers":{"srv":{"type":"stdio","command":"node"}}}`)
		writeFixture(t, filepath.Join(root, "skills", "shared", "SKILL.md"), "# Shared\n")
		writeFixture(t, filepath.Join(root, "MEMORY.md"), "memory\n")
	}
	ids := map[string]bool{}
	for i, home := range homes {
		for _, a := range Discover(context.Background(), testOptions(home)).Assets {
			if ids[a.AssetID] {
				t.Fatalf("home %d 的资产 ID %s（%s/%s）与其他 home 冲突", i, a.AssetID, a.SourceScope, a.SourceKey)
			}
			ids[a.AssetID] = true
		}
	}
}

func TestDiscoverMergesBothDataRoots(t *testing.T) {
	home := t.TempDir()
	workbuddyRoot := filepath.Join(home, ".workbuddy")
	aiRoot := filepath.Join(home, ".workbuddy-ai")
	writeFixture(t, filepath.Join(workbuddyRoot, "settings.json"), `{"permissions":{"defaultMode":"plan"}}`)
	writeFixture(t, filepath.Join(aiRoot, "mcp.json"), `{"mcpServers":{"ai":{"type":"stdio","command":"node"}}}`)

	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("双数据根正常配置应使快照完整")
	}

	settingsScope := scopedScope("workbuddy-user-settings", workbuddyRoot)
	mcpScope := scopedScope("workbuddy-user-mcp", aiRoot)
	var settingsFound, mcpFound bool
	ids := map[string]string{}
	for _, a := range snap.Assets {
		if previous, ok := ids[a.AssetID]; ok {
			t.Fatalf("资产 ID %s 重复：%q 与 %q", a.AssetID, previous, a.SourceKey)
		}
		ids[a.AssetID] = a.SourceKey
		if a.AssetType == inventory.AssetAgent && a.SourceScope == settingsScope && a.SourceKey == "workbuddy:settings" {
			settingsFound = true
		}
		if a.AssetType == inventory.AssetMCPServer && a.SourceScope == mcpScope && a.SourceKey == "workbuddy:mcp:ai" {
			mcpFound = true
		}
	}
	if !settingsFound {
		t.Fatalf("未发现 .workbuddy 的 Settings 资产: %+v", snap.Assets)
	}
	if !mcpFound {
		t.Fatalf("未发现 .workbuddy-ai 的 MCP 资产: %+v", snap.Assets)
	}
}

func TestDiscoverOnlyInternationalRootIsComplete(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".workbuddy-ai", "settings.json"), `{}`)

	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("仅存在 .workbuddy-ai 时应为完整扫描")
	}
	if len(snap.Assets) == 0 {
		t.Fatal("国际版数据根应产生资产")
	}
}

func TestDedupeSameSkillDirectory(t *testing.T) {
	skillPath := filepath.Join(t.TempDir(), "skill", "SKILL.md")
	first := newAsset(inventory.AssetSkill, "workbuddy-user-skills:/a", "workbuddy:skill:one")
	first.SourcePath = skillPath
	first.ContentHash = "hash"
	second := newAsset(inventory.AssetSkill, "workbuddy-project-skills:/b", "workbuddy:skill:two")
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

// Backend 以 PostgreSQL uuid 存储 assets.id；带前缀的 ID 会让整份快照失败。
func TestAssetIDIsUUIDCompatibleAndProductScoped(t *testing.T) {
	uuidHex := regexp.MustCompile(`^[0-9a-f]{32}$`)
	a := assetID(inventory.AssetSkill, "workbuddy:skill:demo")
	b := assetID(inventory.AssetSkill, "workbuddy:skill:other")
	if !uuidHex.MatchString(a) {
		t.Fatalf("asset ID 不是 32 位十六进制: %q", a)
	}
	if a == b {
		t.Fatal("不同 source key 不应得到相同 asset ID")
	}
	if a != assetID(inventory.AssetSkill, "workbuddy:skill:demo") {
		t.Fatal("asset ID 必须对相同输入保持稳定")
	}
}
