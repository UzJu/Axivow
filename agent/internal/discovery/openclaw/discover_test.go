package openclaw

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

type configFixture struct {
	cfg        map[string]string
	pluginPath string
	workspace  string
}

func newConfigFixture(t *testing.T) configFixture {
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
	home := t.TempDir()
	workspace := filepath.Join(home, ".openclaw", "workspace")
	plugins := filepath.Join(home, ".openclaw", "plugins")
	for _, dir := range []string{workspace, plugins} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return configFixture{
		pluginPath: plugins,
		workspace:  workspace,
		cfg: map[string]string{
			"agents":   `{"defaults":{"workspace":` + strconv.Quote(workspace) + `},"entries":{"main":{},"ops":{"workspace":"/srv/ops","model":"mock/mock-tool"}}}`,
			"channels": `{"telegram":{"enabled":true,"accounts":{"default":{},"ops":{}}},"slack":{"enabled":false}}`,
			"plugins":  `{"enabled":true,"allow":["axivow-security"],"load":{"paths":[` + strconv.Quote(plugins) + `]},"entries":{"axivow-security":{"enabled":true,"hooks":{"allowConversationAccess":true,"allowPromptInjection":false}},"other":{"enabled":false}}}`,
			"mcp":      `{"servers":{"docs":{"command":"uvx","args":["mcp-server-fetch","--token","secret-arg"]},"remote":{"url":"https://user:pass@example.com/mcp","transport":"streamable-http","toolFilter":{"exclude":["admin_*"]}}}}`,
			"skills":   `{"entries":{"summarizer":{"enabled":true}},"load":{"extraDirs":[` + strconv.Quote(skillRoot) + `]}}`,
			"models":   `{"mode":"merge","providers":{"mock":{"baseUrl":"https://user:secret@api.example.com/v1","api":"openai-completions","models":[{"id":"m1","name":"One"},{"id":"m2","name":"Two"}]}}}`,
			"hooks":    `{"internal":{"enabled":true,"entries":{"logger":{"enabled":true}}}}`,
		},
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
		RunSkills: func(context.Context, string, string) ([]byte, error) {
			return []byte(`{"skills":[]}`), nil
		},
		packageVersion: func(string, string) (string, string) {
			return "", "测试未提供 package.json"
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

// A whitespace-only command names no executable. It must not be sliced into a
// base name (which panics on an empty field list) and must not be recorded as
// stdio evidence.
func TestDiscoverMCPToleratesWhitespaceOnlyCommand(t *testing.T) {
	fx := newConfigFixture(t)
	cfg := fx.cfg
	cfg["mcp"] = `{"servers":{"blank":{"command":"   "}}}`
	snap := Discover(context.Background(), fixtureOptions(t, cfg))

	asset := assetByKey(snap, "openclaw:mcp:blank")
	if asset == nil {
		t.Fatalf("空白 command 的 MCP 资产缺失: %+v", snap.Assets)
	}
	if _, ok := asset.Metadata["command"]; ok {
		t.Fatalf("空白 command 不得写入元数据: %+v", asset.Metadata)
	}
	if got := asset.Metadata["transport"]; got != "unknown" {
		t.Fatalf("transport = %v，期望 unknown", got)
	}
}

func TestDiscoverMapsAssetsWithoutSecrets(t *testing.T) {
	fx := newConfigFixture(t)
	opts := fixtureOptions(t, fx.cfg)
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
		"openclaw:plugin-path:" + shortFingerprint(fx.pluginPath),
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
	opts := fixtureOptions(t, newConfigFixture(t).cfg)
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

// TestDiscoverReadsPackageVersionWithoutExecuting 模拟实机根因：CLI 是指向包内
// 的 Node 脚本，PATH 无 node；版本应来自 package.json，且不得执行该脚本。
func TestDiscoverReadsPackageVersionWithoutExecuting(t *testing.T) {
	home := t.TempDir()
	pkgDir := filepath.Join(home, ".local", "lib", "node_modules", "openclaw")
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"),
		[]byte(`{"name":"openclaw","version":"2026.10.9"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(pkgDir, "openclaw.mjs")
	if err := os.WriteFile(exe, []byte("#!/usr/bin/env node\nprocess.exit(1)\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{
		Home: home,
		LookPath: func(string) (string, error) {
			return exe, nil
		},
		RunVersion: func(context.Context, string) ([]byte, error) {
			t.Fatal("package.json 可读时不应执行 Node CLI")
			return nil, nil
		},
		ReadConfig: func(context.Context, string, string, string) ([]byte, error) {
			return nil, errPathAbsent
		},
		RunSkills: func(context.Context, string, string) ([]byte, error) {
			return []byte(`{"skills":[]}`), nil
		},
	}
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatalf("包元数据提供版本时应完整: %+v", snap)
	}
	install := assetByKey(snap, "openclaw:install:cli")
	if install == nil {
		t.Fatal("缺少安装资产")
	}
	if install.ProductVersion != "2026.10.9" {
		t.Fatalf("ProductVersion = %q，期望 package.json 的 2026.10.9", install.ProductVersion)
	}
	if _, ok := install.Metadata["version_error"]; ok {
		t.Fatalf("成功时不应有 version_error: %+v", install.Metadata)
	}
}

// TestDiscoverVersionFailureRecordsVersionError 验证版本为空时安装资产仍保留，
// 且 metadata.version_error 给出明确原因。
func TestDiscoverVersionFailureRecordsVersionError(t *testing.T) {
	cases := []struct {
		name string
		run  func(context.Context, string) ([]byte, error)
	}{
		{
			name: "执行失败",
			run: func(context.Context, string) ([]byte, error) {
				return nil, errors.New("openclaw not executable")
			},
		},
		{
			name: "输出中没有版本号",
			run: func(context.Context, string) ([]byte, error) {
				return []byte("openclaw dev build"), nil
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{
				Home: t.TempDir(),
				LookPath: func(string) (string, error) {
					return "/fake/bin/openclaw", nil
				},
				RunVersion: tc.run,
				ReadConfig: func(context.Context, string, string, string) ([]byte, error) {
					return nil, errPathAbsent
				},
				packageVersion: func(string, string) (string, string) {
					return "", "测试未提供 package.json"
				},
			}
			snap := Discover(context.Background(), opts)
			if snap.Complete {
				t.Fatal("版本探测失败必须使来源不完整")
			}
			install := assetByKey(snap, "openclaw:install:cli")
			if install == nil {
				t.Fatal("版本探测失败仍必须保留安装资产")
			}
			if install.ProductVersion != "" {
				t.Fatalf("失败时不得猜测版本: %q", install.ProductVersion)
			}
			reason, _ := install.Metadata["version_error"].(string)
			if reason == "" {
				t.Fatalf("version_error 不能为空: %+v", install.Metadata)
			}
		})
	}
}

// TestDiscoverRuntimeAgentsAreNotInstallEvidence 验证 openclaw:agent:<id> 是运行
// 实例而不是安装点，只有 CLI 资产构成安装表面。
func TestDiscoverRuntimeAgentsAreNotInstallEvidence(t *testing.T) {
	snap := Discover(context.Background(), fixtureOptions(t, nil))
	main := assetByKey(snap, "openclaw:agent:main")
	if main == nil {
		t.Fatal("缺少默认 main agent")
	}
	if main.Metadata["install_evidence"] != false {
		t.Fatalf("运行实例不得作为安装表面: %+v", main.Metadata)
	}
	install := assetByKey(snap, "openclaw:install:cli")
	if install == nil {
		t.Fatal("缺少 CLI 安装资产")
	}
	if install.Metadata["install_evidence"] == false {
		t.Fatalf("CLI 资产应作为安装表面: %+v", install.Metadata)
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
