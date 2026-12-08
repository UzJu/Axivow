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
		kinds[inventory.AssetPrompt] != 2 || kinds[inventory.AssetHook] != 2 || kinds[inventory.AssetModelEndpoint] != 1 {
		t.Fatalf("counts=%v, tool server linked=%v", kinds, servers[key])
	}
}
