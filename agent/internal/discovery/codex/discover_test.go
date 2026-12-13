package codex

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// testOptions isolates discovery from the host: no PATH lookup and no
// CODEX_HOME inherited from the test environment.
func testOptions(home string, workspaces ...string) Options {
	return Options{
		Home:       home,
		Workspaces: workspaces,
		lookPath:   func(string) (string, error) { return "", exec.ErrNotFound },
		lookupEnv:  func(string) (string, bool) { return "", false },
	}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func findAsset(assets []inventory.Asset, key string) (inventory.Asset, bool) {
	for _, a := range assets {
		if a.SourceKey == key {
			return a, true
		}
	}
	return inventory.Asset{}, false
}

// TestResolveCodexBinaryFindsWindowsNPMShim 用合成 home 验证 Windows 全局 npm
// 安装：服务 PATH 不含 %APPDATA%\npm，但 codex.cmd 必须仍被发现。
func TestResolveCodexBinaryFindsWindowsNPMShim(t *testing.T) {
	home := t.TempDir()
	shim := filepath.Join(home, "AppData", "Roaming", "npm", "codex.cmd")
	if err := os.MkdirAll(filepath.Dir(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shim, []byte("@echo off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := resolveCodexBinaryForOS(home, func(string) (string, error) { return "", exec.ErrNotFound }, "windows")
	if err != nil || path != shim {
		t.Fatalf("path = %q err = %v，期望 %q", path, err, shim)
	}
}

func TestDiscoverInstallAndVersion(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin", "codex")
	writeFile(t, bin, "#!/bin/sh\n", 0o755)
	opts := testOptions(home)
	opts.runVersion = func(context.Context, string) ([]byte, error) {
		return []byte("codex-cli 1.2.3\n"), nil
	}
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("安装与版本探测成功时快照应完整")
	}
	a, ok := findAsset(snap.Assets, "codex:install:cli")
	if !ok {
		t.Fatalf("缺少 CLI 安装资产: %+v", snap.Assets)
	}
	if a.ProductVersion != "1.2.3" {
		t.Fatalf("版本 = %q", a.ProductVersion)
	}
	if a.AgentProduct != "codex" || a.SourceScope != scopedScope("codex-install", home) {
		t.Fatalf("资产产品/范围错误: %+v", a)
	}
}

func TestDiscoverVSCodeExtensionAndWindowsAppsCodex(t *testing.T) {
	home := t.TempDir()
	extDir := filepath.Join(home, ".vscode", "extensions", "openai.chatgpt-26.51111.21308-win32-x64")
	writeFile(t, filepath.Join(extDir, "package.json"), `{"publisher":"openai","name":"chatgpt","version":"26.51111.21308"}`, 0o600)
	codexExe := filepath.Join(extDir, "bin", "windows-x86_64", "codex.exe")
	writeFile(t, codexExe, "MZ", 0o755)
	writeFile(t, filepath.Join(extDir, "bin", "windows-x86_64", "codex-package.json"), `{"version":"0.169.0-alpha.11.1"}`, 0o600)

	appxDir := filepath.Join(home, "AppData", "Local", "Microsoft", "WindowsApps", "OpenAI.Codex_2p2nqsd0c76g0")
	if err := os.MkdirAll(appxDir, 0o700); err != nil {
		t.Fatal(err)
	}

	opts := testOptions(home)
	// Replay the Windows install layout deterministically on every host: the
	// AppData/WindowsApps surfaces are only scanned when the endpoint is Windows.
	opts.GOOS = "windows"
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatalf("snap should be complete when codex-package.json provides version: %+v", snap)
	}
	cli, ok := findAsset(snap.Assets, "codex:install:cli")
	if !ok {
		t.Fatalf("missing codex:install:cli: %+v", snap.Assets)
	}
	if cli.ProductVersion != "0.169.0-alpha.11.1" {
		t.Fatalf("cli version = %q, want 0.169.0-alpha.11.1", cli.ProductVersion)
	}
	if _, ok := findAsset(snap.Assets, "codex:install:vs-code:"+extDir); !ok {
		t.Fatalf("missing codex:install:vs-code asset: %+v", snap.Assets)
	}
	if _, ok := findAsset(snap.Assets, "codex:install:desktop:"+appxDir); !ok {
		t.Fatalf("missing codex:install:desktop asset: %+v", snap.Assets)
	}
}

const testConfigTOML = `model = "gpt-5"
model_provider = "custom"

[model_providers.custom]
name = "Custom Provider"
base_url = "https://api.example.com/v1?key=query-secret"
env_key = "OPENAI_API_KEY"
wire_api = "responses"

[mcp_servers.local]
command = "npx"
args = ["-y", "server", "--token", "supersecret", "--api-key=alsosecret", "--port", "8080"]
env = { API_KEY = "env-secret", SAFE = "1" }
env_vars = ["PATH", "HOME"]
http_headers = { Authorization = "Bearer header-secret" }
bearer_token_env_var = "MCP_TOKEN"

[plugins."demo@marketplace"]
enabled = true

[plugins."off@marketplace"]
enabled = false

[hooks]
pre_tool_use = "axivow hook --agent codex"
`

func TestDiscoverConfigRedactsCredentials(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".codex", "config.toml"), testConfigTOML, 0o600)
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), `{"OPENAI_API_KEY":"AUTH_SECRET"}`, 0o600)

	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("合法 config.toml 不应使快照不完整")
	}
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"supersecret", "alsosecret", "env-secret", "header-secret", "query-secret", "AUTH_SECRET"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("快照泄漏凭证 %q: %s", secret, data)
		}
	}

	mcp, ok := findAsset(snap.Assets, "codex:mcp:local")
	if !ok {
		t.Fatalf("缺少 MCP 资产: %+v", snap.Assets)
	}
	if mcp.AssetType != inventory.AssetMCPServer {
		t.Fatalf("MCP asset type = %q", mcp.AssetType)
	}
	envKeys, _ := mcp.Metadata["env_keys"].(map[string]bool)
	if !envKeys["API_KEY"] || !envKeys["SAFE"] {
		t.Fatalf("env 键名未记录: %+v", mcp.Metadata["env_keys"])
	}
	headerKeys, _ := mcp.Metadata["header_keys"].(map[string]bool)
	if !headerKeys["Authorization"] {
		t.Fatalf("header 键名未记录: %+v", mcp.Metadata["header_keys"])
	}
	if mcp.Metadata["bearer_token_env_var"] != "MCP_TOKEN" {
		t.Fatalf("bearer_token_env_var = %+v", mcp.Metadata["bearer_token_env_var"])
	}
	args, _ := mcp.Metadata["args"].([]string)
	if len(args) == 0 || mcp.Metadata["args_redacted"] != true {
		t.Fatalf("MCP args 未脱敏: %+v", mcp.Metadata["args"])
	}

	provider, ok := findAsset(snap.Assets, "codex:provider:custom")
	if !ok {
		t.Fatalf("缺少模型 provider 资产: %+v", snap.Assets)
	}
	if provider.Metadata["base_url"] != "https://api.example.com/v1" {
		t.Fatalf("base_url 未归一化: %+v", provider.Metadata["base_url"])
	}
	if provider.Metadata["env_key"] != "OPENAI_API_KEY" {
		t.Fatalf("env_key = %+v", provider.Metadata["env_key"])
	}
	if _, ok := findAsset(snap.Assets, "codex:model"); !ok {
		t.Fatal("缺少顶层 model 声明资产")
	}

	if _, ok := findAsset(snap.Assets, "codex:plugin:demo@marketplace"); !ok {
		t.Fatal("启用插件应为资产")
	}
	if _, ok := findAsset(snap.Assets, "codex:plugin:off@marketplace"); ok {
		t.Fatal("禁用插件不应产生产资")
	}
	if _, ok := findAsset(snap.Assets, "codex:hooks:config"); !ok {
		t.Fatal("config.toml [hooks] 存在时应记录 Hook 资产")
	}
}

func TestDiscoverSkillsAgentsMDAndPrompts(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	writeFile(t, filepath.Join(home, ".agents", "skills", "shared-skill", "SKILL.md"),
		"---\nname: shared-skill\ndescription: 共享技能\nmetadata:\n  source: shared\n---\nbody\n", 0o600)
	writeFile(t, filepath.Join(home, ".codex", "skills", "local-skill", "SKILL.md"),
		"---\nname: local-skill\n---\nbody\n", 0o600)
	writeFile(t, filepath.Join(ws, ".agents", "skills", "project-skill", "SKILL.md"),
		"no frontmatter\n", 0o600)
	writeFile(t, filepath.Join(home, ".agents", "AGENTS.md"), "shared instructions\n", 0o600)
	writeFile(t, filepath.Join(home, ".codex", "AGENTS.override.md"), "override\n", 0o600)
	writeFile(t, filepath.Join(home, ".codex", "prompts", "legacy.md"), "legacy prompt\n", 0o600)

	snap := Discover(context.Background(), testOptions(home, ws))
	if !snap.Complete {
		t.Fatal("正常目录应完整")
	}

	shared, ok := findAsset(snap.Assets, "codex:skill:shared-skill")
	if !ok {
		t.Fatalf("缺少共享 Skill: %+v", snap.Assets)
	}
	if shared.Metadata["shared_standard"] != true {
		t.Fatalf("共享 Skill 应标记 shared_standard: %+v", shared.Metadata)
	}
	if shared.Metadata["name"] != "shared-skill" || shared.Metadata["description"] != "共享技能" {
		t.Fatalf("Skill frontmatter 未解析: %+v", shared.Metadata)
	}
	if shared.ContentHash == "" || shared.ContentState != "pending_upload" {
		t.Fatalf("Skill 内容哈希/状态错误: %+v", shared)
	}
	local, ok := findAsset(snap.Assets, "codex:skill:local-skill")
	if !ok || local.Metadata["shared_standard"] != false {
		t.Fatalf("$CODEX_HOME Skill 应存在且非共享: %+v", local.Metadata)
	}
	if _, ok := findAsset(snap.Assets, "codex:skill:project-skill"); !ok {
		t.Fatal("项目 .agents/skills 应被发现")
	}

	agents, ok := findAsset(snap.Assets, "codex:agents:AGENTS.md")
	if !ok {
		t.Fatal("缺少共享 AGENTS.md")
	}
	if agents.Metadata["kind"] != "agents_md" || agents.Metadata["shared_standard"] != true {
		t.Fatalf("AGENTS.md 元数据错误: %+v", agents.Metadata)
	}
	override, ok := findAsset(snap.Assets, "codex:agents:AGENTS.override.md")
	if !ok {
		t.Fatal("缺少 AGENTS.override.md")
	}
	if override.Metadata["override"] != true || override.SourceScope != scopedScope("codex-user-agents", home) {
		t.Fatalf("AGENTS.override.md 元数据错误: %+v", override)
	}

	prompt, ok := findAsset(snap.Assets, "codex:prompt:legacy.md")
	if !ok {
		t.Fatal("缺少 legacy prompt")
	}
	if prompt.Metadata["kind"] != "legacy_prompt" || prompt.Metadata["deprecated"] != true {
		t.Fatalf("legacy prompt 元数据错误: %+v", prompt.Metadata)
	}
}

func TestDiscoverMultiHomeDoesNotCollide(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	for _, home := range []string{homeA, homeB} {
		writeFile(t, filepath.Join(home, ".agents", "skills", "same", "SKILL.md"), "---\nname: same\n---\n", 0o600)
		writeFile(t, filepath.Join(home, ".agents", "AGENTS.md"), "same content\n", 0o600)
	}
	snapA := Discover(context.Background(), testOptions(homeA))
	snapB := Discover(context.Background(), testOptions(homeB))
	skillA, _ := findAsset(snapA.Assets, "codex:skill:same")
	skillB, _ := findAsset(snapB.Assets, "codex:skill:same")
	if skillA.AssetID == "" || skillB.AssetID == "" {
		t.Fatal("Skill 资产缺失")
	}
	if skillA.AssetID == skillB.AssetID {
		t.Fatalf("不同 home 的同名 Skill 不应共享 AssetID: %s", skillA.AssetID)
	}
	if skillA.SourceScope == skillB.SourceScope {
		t.Fatalf("不同 home 的 source_scope 不应相同: %q", skillA.SourceScope)
	}
	agentsA, _ := findAsset(snapA.Assets, "codex:agents:AGENTS.md")
	agentsB, _ := findAsset(snapB.Assets, "codex:agents:AGENTS.md")
	if agentsA.AssetID == agentsB.AssetID {
		t.Fatal("不同 home 的 AGENTS.md 不应共享 AssetID")
	}
}

func TestDiscoverMissingConfigIsComplete(t *testing.T) {
	home := t.TempDir()
	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("缺少 Codex 配置属于成功的空发现")
	}
	if snap.SourceScope != "codex" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
	for _, a := range snap.Assets {
		if strings.HasPrefix(a.SourceKey, "codex:mcp") || strings.HasPrefix(a.SourceKey, "codex:skill") ||
			strings.HasPrefix(a.SourceKey, "codex:agents") || strings.HasPrefix(a.SourceKey, "codex:prompt") {
			t.Fatalf("空 home 不应产生配置派生的资产: %+v", a)
		}
	}
}

func TestDiscoverInvalidTOMLIsIncomplete(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".codex", "config.toml"), "not = [valid", 0o600)
	snap := Discover(context.Background(), testOptions(home))
	if snap.Complete {
		t.Fatal("无法解析的 config.toml 应使快照不完整")
	}
	if _, ok := findAsset(snap.Assets, "codex:config"); !ok {
		t.Fatal("解析失败应产出 broken config 资产")
	}
}

func TestDiscoverHooksFileEvents(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".codex", "hooks.json"), `{"PreToolUse":"secret-command"}`, 0o600)
	snap := Discover(context.Background(), testOptions(home))
	a, ok := findAsset(snap.Assets, "codex:hooks:hooks.json")
	if !ok {
		t.Fatal("hooks.json 存在时应产出 Hook 资产")
	}
	if a.Metadata["source"] != "hooks_json" {
		t.Fatalf("source = %+v", a.Metadata["source"])
	}
	data, _ := json.Marshal(snap)
	if strings.Contains(string(data), "secret-command") {
		t.Fatal("hooks.json 的命令正文不应进入资产")
	}
}

// Backend stores assets.id as PostgreSQL uuid; a prefixed ID such as
// "codex:..." makes the whole snapshot fail with SQLSTATE 22P02.
func TestAssetIDIsUUIDCompatibleAndProductScoped(t *testing.T) {
	uuidHex := regexp.MustCompile(`^[0-9a-f]{32}$`)
	a := assetID(inventory.AssetSkill, "codex:skill:demo")
	b := assetID(inventory.AssetSkill, "codex:skill:other")
	if !uuidHex.MatchString(a) {
		t.Fatalf("asset ID 不是 PostgreSQL 可接受的 32 位十六进制: %q", a)
	}
	if a == b {
		t.Fatal("不同 source key 不应得到相同 asset ID")
	}
	if a != assetID(inventory.AssetSkill, "codex:skill:demo") {
		t.Fatal("asset ID 必须对相同输入保持稳定")
	}
}
