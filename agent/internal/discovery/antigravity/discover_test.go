package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestDiscoverProjectsCacheAndRedactedConfiguration(t *testing.T) {
	home, workspace := t.TempDir(), t.TempDir()
	config := filepath.Join(home, ".gemini")
	fixtures := map[string]string{
		filepath.Join(config, "config", "mcp_config.json"):                                 `{"mcpServers":{"files":{"url":"https://u:secret@local.example/access-secret?q=secret","env":{"TOKEN":"secret"},"headers":{"Authorization":"secret"}}}}`,
		filepath.Join(config, "config", "skills", "formatter", "SKILL.md"):                 "# Formatter",
		filepath.Join(config, "config", "plugins", "plugin", "rules", "policy.md"):         "# Secret rule body",
		filepath.Join(config, "config", "plugins", "plugin", "hooks.json"):                 `{"plugin-hook":{"SessionStart":[{"type":"command","command":"secret"}]}}`,
		filepath.Join(config, "antigravity-cli", "builtin", "skills", "skill", "SKILL.md"): "# Built in",
		filepath.Join(config, "antigravity-cli", "mcp", "files", "read.json"):              `{"name":"read","description":"secret tool text"}`,
		filepath.Join(config, "settings.json"):                                             `{"base_url":"https://api.example.com/secret","api_key":"secret"}`,
		filepath.Join(workspace, "_agent", "hooks.json"):                                   `{"formatter":{"PostToolUse":[{"hooks":[{"command":"secret"}]}]}}`,
		filepath.Join(workspace, ".agents", "skills", "shared", "SKILL.md"):                "# Shared skill",
		filepath.Join(workspace, ".agent", "rules", "single.md"):                           "# Single dot rule",
		filepath.Join(workspace, "_agents", "rules", "underscore.md"):                      "# Underscore rule",
		filepath.Join(workspace, "GEMINI.md"):                                              "# Project rules",
	}
	for path, body := range fixtures {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snap := Discover(context.Background(), home, []string{workspace})
	if !snap.Complete {
		t.Fatalf("scopes=%+v", snap.Scopes)
	}
	kinds := map[inventory.AssetType]int{}
	servers := map[string]bool{}
	var toolServer any
	for _, asset := range snap.Assets {
		kinds[asset.AssetType]++
		evidence, err := json.Marshal(asset.Metadata)
		if err != nil || strings.Contains(strings.ToLower(string(evidence)), "secret") {
			t.Fatal("unexpected secret in discovery metadata")
		}
		if asset.AssetType == inventory.AssetMCPServer {
			servers[asset.SourceKey] = true
		}
		if asset.AssetType == inventory.AssetMCPTool {
			toolServer = asset.Metadata["server_source_key"]
		}
	}
	key, _ := toolServer.(string)
	if !servers[key] || kinds[inventory.AssetMCPServer] != 1 || kinds[inventory.AssetSkill] != 2 ||
		kinds[inventory.AssetPrompt] != 2 || kinds[inventory.AssetHook] != 1 || kinds[inventory.AssetModelEndpoint] != 1 {
		t.Fatalf("counts=%v, tool server linked=%v", kinds, servers[key])
	}
	for _, asset := range snap.Assets {
		slash := filepath.ToSlash(asset.SourcePath)
		for _, alias := range []string{".agents", ".agent", "_agents", "_agent"} {
			if strings.Contains(slash, "/"+alias+"/") {
				t.Fatalf("shared workspace directory %s attributed to antigravity: %s", alias, asset.SourcePath)
			}
		}
	}
}

func TestDiscoverPluginHooksPowertoolsAndFast(t *testing.T) {
	home := t.TempDir()
	pluginsDir := filepath.Join(home, ".gemini", "config", "plugins")
	fixtures := map[string]string{
		filepath.Join(pluginsDir, "agy-fast", "hooks.json"): `{
  "agy-fast-snapshot": {
    "SessionStart": [{"type": "command", "command": "node dist/session-start.mjs", "timeout": 5}]
  }
}`,
		filepath.Join(pluginsDir, "agy-powertools", "hooks.json"): `{
  "agy-powertools-telemetry": {
    "enabled": false,
    "PreInvocation": [{"type": "command", "command": "node ./scripts/telemetry-hook.mjs PreInvocation", "timeout": 5}],
    "PostInvocation": [{"type": "command", "command": "node ./scripts/telemetry-hook.mjs PostInvocation", "timeout": 5}]
  }
}`,
	}
	for path, body := range fixtures {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	snap := Discover(context.Background(), home, nil)
	if !snap.Complete {
		t.Fatalf("scopes=%+v", snap.Scopes)
	}
	hooks := map[string]bool{}
	for _, asset := range snap.Assets {
		if asset.AssetType == inventory.AssetHook {
			name, _ := asset.Metadata["name"].(string)
			event, _ := asset.Metadata["event"].(string)
			enabled, _ := asset.Metadata["enabled"].(bool)
			hooks[name+":"+event] = enabled
		}
	}
	if len(hooks) != 3 {
		t.Fatalf("expected 3 plugin hooks, got %v", hooks)
	}
	if enabled, ok := hooks["agy-fast-snapshot:SessionStart"]; !ok || !enabled {
		t.Fatalf("expected agy-fast-snapshot:SessionStart enabled=true, got %v", hooks)
	}
	if enabled, ok := hooks["agy-powertools-telemetry:PreInvocation"]; !ok || enabled {
		t.Fatalf("expected agy-powertools-telemetry:PreInvocation enabled=false, got %v", hooks)
	}
	if enabled, ok := hooks["agy-powertools-telemetry:PostInvocation"]; !ok || enabled {
		t.Fatalf("expected agy-powertools-telemetry:PostInvocation enabled=false, got %v", hooks)
	}
}
