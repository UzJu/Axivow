package deepseekharness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter/deepseekharness"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDSHStaticSkillRoots 覆盖用户/项目根、目录包与 flat 包，并保留同名多来源。
func TestDSHStaticSkillRoots(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "work")
	writeFile(t, filepath.Join(root, ".dsh", "skills", "review", "SKILL.md"),
		"---\nname: review\ndescription: user skill\n---\nbody\n")
	writeFile(t, filepath.Join(root, ".agents", "skills", "shared.md"),
		"---\nname: shared\ndescription: agents catalog\n---\nbody\n")
	writeFile(t, filepath.Join(workspace, ".dsh", "skills", "review", "SKILL.md"),
		"---\nname: review\ndescription: project skill\n---\nbody\n")
	writeFile(t, filepath.Join(workspace, ".dsh", "skills", "no-frontmatter.md"), "# not a skill\n")

	opts := options(root)
	opts.Workspaces = []string{workspace}
	snap := Discover(context.Background(), opts)

	var reviews []inventory.Asset
	for _, asset := range snap.Assets {
		if asset.AssetType == inventory.AssetSkill && asset.Metadata["name"] == "review" {
			reviews = append(reviews, asset)
		}
	}
	if len(reviews) != 2 {
		t.Fatalf("same-name skills from two roots must both be kept, got %d", len(reviews))
	}
	for _, asset := range reviews {
		if asset.SourceHash == "" || asset.ContentState != "pending_upload" {
			t.Fatalf("skill %s missing content hash or pending_upload state (%q)", asset.SourcePath, asset.ContentState)
		}
		if asset.Metadata["loaded"] != false {
			t.Fatalf("static discovery must not claim loaded: %v", asset.Metadata)
		}
	}
	for _, asset := range snap.Assets {
		if strings.HasSuffix(asset.SourcePath, "no-frontmatter.md") {
			t.Fatalf("file without frontmatter must be ignored: %+v", asset)
		}
	}
}

// TestDSHMCPConfigNeverLeaksSecrets：只采集 transport/command/url 与 env/header 键名。
func TestDSHMCPConfigNeverLeaksSecrets(t *testing.T) {
	root := t.TempDir()
	profileDir := filepath.Join(root, ".dsh", "profiles", "web")
	writeFile(t, filepath.Join(profileDir, "package.json"), `{"name":"web","dsh":{"profile":{"bundles":[]}}}`)
	writeFile(t, filepath.Join(profileDir, "cordis.patch.yml"), `
- id: mcp-local
  name: '@deepseek-ai/dsh-mcp-client'
  config:
    transport: stdio
    command: npx
    env:
      GITHUB_TOKEN: ghp_SUPER_SECRET_VALUE
    headers:
      Authorization: Bearer SECRET
- id: mcp-http
  name: '@deepseek-ai/dsh-mcp-client'
  config:
    transport: streamable-http
    url: https://mcp.example.com/sse
    headers:
      x-api-key: sk-hidden
- id: mcp-dynamic
  name: '@deepseek-ai/dsh-mcp-client'
  config: !!js process.env.TRANSPORT
`)
	opts := options(root)
	snap := Discover(context.Background(), opts)

	var servers int
	for _, asset := range snap.Assets {
		if asset.AssetType != inventory.AssetMCPServer {
			continue
		}
		servers++
		encoded, _ := json.Marshal(asset)
		for _, secret := range []string{"ghp_SUPER_SECRET_VALUE", "Bearer SECRET", "sk-hidden"} {
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("secret leaked into asset: %s", encoded)
			}
		}
		if keys, ok := asset.Metadata["env_keys"].([]string); ok {
			for _, key := range keys {
				if key != "GITHUB_TOKEN" {
					t.Fatalf("unexpected env key %q", key)
				}
			}
		}
	}
	if servers != 3 {
		t.Fatalf("mcp servers = %d, want 3", servers)
	}
}

// TestDSHInstructionsAreCandidatesNotLoaded：静态存在只证明候选。
func TestDSHInstructionsAreCandidatesNotLoaded(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "work")
	writeFile(t, filepath.Join(workspace, "AGENTS.md"), "project rules\n")
	writeFile(t, filepath.Join(root, ".dsh", "AGENTS.md"), "user rules\n")
	opts := options(root)
	opts.Workspaces = []string{workspace}
	snap := Discover(context.Background(), opts)

	var found int
	for _, asset := range snap.Assets {
		if asset.AssetType != inventory.AssetPrompt {
			continue
		}
		found++
		if asset.SourceHash == "" {
			t.Fatalf("instruction missing hash: %+v", asset)
		}
		if asset.Metadata["candidate"] != true || asset.Metadata["loaded"] != false {
			t.Fatalf("instruction metadata = %v", asset.Metadata)
		}
	}
	if found < 2 {
		t.Fatalf("instructions found = %d, want at least user + project", found)
	}
}

// TestDSHAbsentProducesNoAssetsFromWorkspaceInstructions：产品未安装时，工作区
// CLAUDE.md/AGENTS.md 属于配置该工作区的其他产品，不能归属为 DSH 资产。
func TestDSHAbsentProducesNoAssetsFromWorkspaceInstructions(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "work")
	writeFile(t, filepath.Join(workspace, "CLAUDE.md"), "project rules\n")
	opts := options(root)
	opts.ResolveDSH = func(string, string) (string, string) { return "", "not found" }
	opts.Workspaces = []string{workspace}
	// 无 CLI、无显式 binary_path、无 ~/.dsh、无项目 .dsh。
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatalf("snapshot incomplete: %+v", snap)
	}
	if len(snap.Assets) != 0 {
		t.Fatalf("未安装 DSH 时不应产生资产: %+v", snap.Assets)
	}
}

// TestDSHModelEndpointsFromStaticConfig：只读非秘密字段。
func TestDSHModelEndpointsFromStaticConfig(t *testing.T) {
	root := t.TempDir()
	profileDir := filepath.Join(root, ".dsh", "profiles", "web")
	writeFile(t, filepath.Join(profileDir, "package.json"), `{"name":"web","dsh":{"profile":{"bundles":[]}}}`)
	writeFile(t, filepath.Join(profileDir, "cordis.yml"), `
- id: llm-deepseek
  name: '@deepseek-ai/dsh-llm-deepseek'
  config:
    provider: deepseek
    model: deepseek-chat
    base_url: https://api.deepseek.com
`)
	snap := Discover(context.Background(), options(root))
	var endpoints int
	for _, asset := range snap.Assets {
		if asset.AssetType != inventory.AssetModelEndpoint {
			continue
		}
		endpoints++
		if asset.Metadata["provider"] != "deepseek" || asset.Metadata["model"] != "deepseek-chat" {
			t.Fatalf("model metadata = %v", asset.Metadata)
		}
	}
	if endpoints != 1 {
		t.Fatalf("model endpoints = %d, want 1", endpoints)
	}
}

// TestDSHRuntimeInventoryMergesStaticSkill：运行时观察补 runtime_visible，不重复资产。
func TestDSHRuntimeInventoryMergesStaticSkill(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".dsh", "profiles", "web", "package.json"),
		`{"name":"web","dsh":{"profile":{"bundles":[]}}}`)
	writeFile(t, filepath.Join(root, ".dsh", "skills", "review", "SKILL.md"),
		"---\nname: review\ndescription: review skill\n---\nbody\n")
	stateDir := filepath.Join(root, ".axivow")
	spool := filepath.Join(stateDir, "events.jsonl")
	writeFile(t, spool, "")

	instance := deepseekharness.InstanceIDFor(filepath.Join(root, ".dsh"), "web")
	ctx := map[string]any{"profile": "web", "harness_home": filepath.Join(root, ".dsh"), "runtime_id": "runtime-1"}
	observation := map[string]any{
		"schema": "axivow.deepseek-harness.inventory/v1", "snapshot_id": "s1",
		"runtime_id": "runtime-1", "profile": "web", "harness_home": filepath.Join(root, ".dsh"),
		"scope": "global", "generation": 1, "part_index": 0, "part_count": 1, "complete": true,
		"items": []map[string]any{
			{"kind": "skill", "name": "review", "path": filepath.Join(root, ".dsh", "skills", "review", "SKILL.md"), "provider": "filesystem"},
			{"kind": "tool", "name": "bash", "visibility": "visible_in_scope", "definition_hash": "abc"},
		},
	}
	payload, err := json.Marshal(map[string]any{
		"schema": "axivow.deepseek-harness.bridge/v2", "event_id": "inv-1",
		"event_name": "AxivowInventoryObservation", "harness_version": "0.2.2-alpha.2",
		"plugin_version": "0.2.0", "profile": "web", "received_at_ms": 1761912345000,
		"event": observation, "ctx": ctx,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := deepseekharness.HandleHook(strings.NewReader(string(payload)), &strings.Builder{}, runtime.Policy{}, spool, instance); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}

	if rec, recErr := deepseekharness.ReadInventoryRecord(stateDir, instance, "global"); recErr != nil || rec == nil {
		t.Fatalf("inventory record missing: %+v err=%v", rec, recErr)
	}
	opts := options(root)
	opts.StateDir = stateDir
	snap := Discover(context.Background(), opts)
	var skills, tools int
	for _, asset := range snap.Assets {
		if asset.AssetType == inventory.AssetSkill && asset.Metadata["name"] == "review" {
			skills++
			if asset.Metadata["runtime_visible"] != true {
				t.Fatalf("static skill not merged with runtime visibility: %v", asset.Metadata)
			}
		}
		if asset.AssetType == inventory.AssetMCPTool {
			tools++
			if asset.Metadata["mcp_source"] != "unassigned" {
				t.Fatalf("mcp source must stay unassigned: %v", asset.Metadata)
			}
		}
	}
	if skills != 1 || tools != 1 {
		t.Fatalf("skills=%d tools=%d", skills, tools)
	}
}

func TestDSHDistributionLayersAndStableProfileKeys(t *testing.T) {
	home := t.TempDir()
	prefix := filepath.Join(home, "npm")
	shim := filepath.Join(prefix, "dsh.ps1")
	writeFile(t, shim, "must not execute")
	distro := filepath.Join(prefix, "node_modules", "@deepseek-ai", "dsh")
	writeFile(t, filepath.Join(distro, "package.json"), `{"name":"@deepseek-ai/dsh","version":"0.2.2-rc.5"}`)
	module := filepath.Join(distro, "node_modules", "@deepseek-ai", "dsh-web-app")
	writeFile(t, filepath.Join(module, "package.json"), `{"name":"@deepseek-ai/dsh-web-app","dsh":{"bundle":{"patch":["first.yml","second.yml","third.yml","fourth.yml","fifth.yml"]}}}`)
	for _, profile := range []string{"alpha", "beta"} {
		dir := filepath.Join(home, ".dsh", "profiles", profile)
		writeFile(t, filepath.Join(dir, "package.json"), `{"dsh":{"profile":{"bundles":["@deepseek-ai/dsh-web-app"]}}}`)
		writeFile(t, filepath.Join(dir, "node_modules", "@deepseek-ai", "dsh-web-app", "package.json"), "invalid local fallback")
		writeFile(t, filepath.Join(dir, "cordis.patch.yml"), "- id: removed\n  remove: true\n")
	}
	writeFile(t, filepath.Join(module, "first.yml"), `- insert:
  - id: files
    name: '@deepseek-ai/dsh-mcp-client'
    config: {transport: stdio, command: npx, serverName: files}
  - id: removed
    name: '@deepseek-ai/dsh-mcp-client'
    config: {transport: stdio, command: npx}
`)
	writeFile(t, filepath.Join(module, "second.yml"), "- id: files\n  disabled: true\n")
	writeFile(t, filepath.Join(module, "third.yml"), "- id: removed\n  disabled: false\n")
	writeFile(t, filepath.Join(module, "fourth.yml"), "[]")
	writeFile(t, filepath.Join(module, "fifth.yml"), "- id: files\n  disabled: true\n")
	writeFile(t, filepath.Join(home, ".dsh", "cordis.patch.yml"), "- id: files\n  disabled: false\n")
	snap := Discover(context.Background(), Options{Home: home, ResolveDSH: func(string, string) (string, string) { return shim, "" }})
	if !snap.Complete {
		t.Fatal("expected a complete installation-backed scan")
	}
	keys := map[string]bool{}
	for _, asset := range snap.Assets {
		if asset.AssetType != inventory.AssetMCPServer {
			continue
		}
		if keys[asset.SourceKey] || strings.ContainsRune(asset.SourceKey, 0) || asset.Metadata["name"] != "files" {
			t.Fatalf("invalid row evidence %v", asset.Metadata)
		}
		keys[asset.SourceKey] = true
	}
	if len(keys) != 2 {
		t.Fatalf("server count=%d", len(keys))
	}
}
