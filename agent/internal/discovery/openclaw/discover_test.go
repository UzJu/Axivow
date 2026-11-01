package openclaw

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func configFixture(t *testing.T) map[string]string {
	t.Helper()
	skillRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(skillRoot, "reviewer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillRoot, "reviewer", "SKILL.md"), []byte("# reviewer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillRoot, "SKILL.md"), []byte("# root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"agents":   `{"defaults":{"workspace":"/home/spike/.openclaw/workspace"},"entries":{"main":{},"ops":{"workspace":"/srv/ops","model":"mock/mock-tool"}}}`,
		"channels": `{"telegram":{"enabled":true,"accounts":{"default":{},"ops":{}}},"slack":{"enabled":false}}`,
		"plugins":  `{"enabled":true,"allow":["axivow-security"],"load":{"paths":["/home/spike/.openclaw/plugins"]},"entries":{"axivow-security":{"enabled":true,"hooks":{"allowConversationAccess":true,"allowPromptInjection":false}},"other":{"enabled":false}}}`,
		"mcp":      `{"servers":{"docs":{"command":"uvx","args":["mcp-server-fetch","--token","secret-arg"]},"remote":{"url":"https://user:pass@example.com/mcp","transport":"streamable-http","toolFilter":{"exclude":["admin_*"]}}}}`,
		"skills":   `{"entries":{"summarizer":{"enabled":true}},"load":{"extraDirs":["` + skillRoot + `"]}}`,
		"models":   `{"mode":"merge","providers":{"mock":{"baseUrl":"https://user:secret@api.example.com/v1","api":"openai-completions","models":[{"id":"m1","name":"One"},{"id":"m2","name":"Two"}]}}}`,
		"hooks":    `{"internal":{"enabled":true,"entries":{"logger":{"enabled":true}}}}`,
	}
}

func fixtureOptions(t *testing.T, cfg map[string]string) Options {
	t.Helper()
	return Options{
		Home: t.TempDir(),
		LookPath: func(string) (string, error) {
			return "/fake/bin/openclaw", nil
		},
		RunVersion: func(context.Context, string) ([]byte, error) {
			return []byte("OpenClaw 2026.10.9 (8b18b55)"), nil
		},
		ReadConfig: func(_ context.Context, _, _, path string) ([]byte, error) {
			data, ok := cfg[path]
			if !ok || data == "" {
				return nil, errPathAbsent
			}
			return []byte(data), nil
		},
	}
}

func assetByKey(snap inventory.Snapshot, key string) *inventory.Asset {
	for i := range snap.Assets {
		if snap.Assets[i].SourceKey == key {
			return &snap.Assets[i]
		}
	}
	return nil
}

func TestDiscoverMapsAssetsWithoutSecrets(t *testing.T) {
	opts := fixtureOptions(t, configFixture(t))
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("完整夹具应产生完整快照")
	}
	if snap.AgentProduct != "openclaw" || snap.SourceScope != "openclaw" {
		t.Fatalf("snapshot product/scope = %q/%q", snap.AgentProduct, snap.SourceScope)
	}
	if len(snap.Assets) != 15 {
		t.Fatalf("资产数量 = %d，期望 15: %v", len(snap.Assets), assetKeys(snap))
	}
	for _, key := range []string{
		"openclaw:install:cli",
		"openclaw:agent:main", "openclaw:agent:ops",
		"openclaw:channel:telegram", "openclaw:channel:slack",
		"openclaw:plugin:axivow-security", "openclaw:plugin:other",
		"openclaw:plugin-path:" + shortFingerprint("/home/spike/.openclaw/plugins"),
		"openclaw:skill:summarizer",
		"openclaw:mcp:docs", "openclaw:mcp:remote",
		"openclaw:model:mock",
		"openclaw:hook:logger",
	} {
		if assetByKey(snap, key) == nil {
			t.Errorf("缺少资产 %s", key)
		}
	}
	if countType(snap, inventory.AssetSkill) != 3 {
		t.Fatalf("skill 资产应为 entry + 两个 SKILL.md，得到 %d", countType(snap, inventory.AssetSkill))
	}

	model := assetByKey(snap, "openclaw:model:mock")
	if model == nil {
		t.Fatal("缺少 model endpoint")
	}
	if host, _ := model.Metadata["base_url_host"].(string); host != "https://api.example.com" {
		t.Fatalf("base_url_host = %q", host)
	}
	if ids, _ := model.Metadata["model_ids"].([]string); len(ids) != 2 {
		t.Fatalf("model_ids = %v", model.Metadata["model_ids"])
	}

	mcpDocs := assetByKey(snap, "openclaw:mcp:docs")
	if mcpDocs == nil || mcpDocs.Metadata["command"] != "uvx" {
		t.Fatalf("mcp docs = %+v", mcpDocs)
	}
	if _, ok := mcpDocs.Metadata["args"]; ok {
		t.Fatal("MCP args 可能含凭证，不得进入资产元数据")
	}
	mcpRemote := assetByKey(snap, "openclaw:mcp:remote")
	if host, _ := mcpRemote.Metadata["url_host"].(string); host != "https://example.com" {
		t.Fatalf("url_host = %q", host)
	}

	plugin := assetByKey(snap, "openclaw:plugin:axivow-security")
	if plugin == nil || plugin.Metadata["allow_conversation_access"] != true {
		t.Fatalf("plugin metadata = %+v", plugin)
	}

	encoded, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-arg", "user:pass", "user:secret", "apiKey"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("快照包含敏感值 %q", secret)
		}
	}
}

func TestDiscoverMissingPathsAreComplete(t *testing.T) {
	opts := fixtureOptions(t, nil)
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("配置路径缺失应视为完整空结果")
	}
	if len(snap.Assets) != 2 {
		t.Fatalf("只应有安装与默认 agent 资产，得到 %v", assetKeys(snap))
	}
	if assetByKey(snap, "openclaw:agent:main") == nil {
		t.Fatal("应报告默认 main agent")
	}
}

func TestDiscoverReadFailureMarksIncomplete(t *testing.T) {
	opts := fixtureOptions(t, configFixture(t))
	base := opts.ReadConfig
	opts.ReadConfig = func(ctx context.Context, exe, home, path string) ([]byte, error) {
		if path == "mcp" {
			return nil, errors.New("openclaw config get mcp failed")
		}
		return base(ctx, exe, home, path)
	}
	snap := Discover(context.Background(), opts)
	if snap.Complete {
		t.Fatal("读取失败必须标记为不完整")
	}
	if assetByKey(snap, "openclaw:mcp:docs") != nil {
		t.Fatal("读取失败时不得伪造 MCP 资产")
	}
}

func TestDiscoverWithoutInstallIsCompleteEmpty(t *testing.T) {
	opts := Options{
		Home: t.TempDir(),
		LookPath: func(string) (string, error) {
			return "", errors.New("not found")
		},
	}
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("未安装且无配置应报告完整的空发现")
	}
	if len(snap.Assets) != 0 {
		t.Fatalf("未安装不应有资产，得到 %v", assetKeys(snap))
	}
}

func assetKeys(snap inventory.Snapshot) []string {
	keys := make([]string, 0, len(snap.Assets))
	for _, a := range snap.Assets {
		keys = append(keys, a.SourceKey)
	}
	return keys
}

func countType(snap inventory.Snapshot, assetType inventory.AssetType) int {
	n := 0
	for _, a := range snap.Assets {
		if a.AssetType == assetType {
			n++
		}
	}
	return n
}
