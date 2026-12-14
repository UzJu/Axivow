package sharedworkspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverSharedWorkspaceAssetsAreUnattributed(t *testing.T) {
	workspace := t.TempDir()
	writeFile(t, filepath.Join(workspace, ".agents", "skills", "shared", "SKILL.md"), "# Shared skill")
	writeFile(t, filepath.Join(workspace, ".agents", "rules", "policy.md"), "# Shared rule")
	writeFile(t, filepath.Join(workspace, ".agents", "hooks.json"), `{"formatter":{"PreToolUse":[{"command":"secret-command"}]}}`)
	writeFile(t, filepath.Join(workspace, ".agents", "mcp_config.json"),
		`{"mcpServers":{"files":{"url":"https://u:secret@local.example/path?token=secret","env":{"TOKEN":"secret"},"headers":{"Authorization":"secret"}}}}`)
	writeFile(t, filepath.Join(workspace, ".agent", "skills", "single", "SKILL.md"), "# Single dot skill")
	writeFile(t, filepath.Join(workspace, "_agents", "rules", "underscore.md"), "# Underscore rule")
	writeFile(t, filepath.Join(workspace, "_agent", "hooks.json"), `{"single":{"Stop":[{"command":"x"}]}}`)

	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	snap := Discover(context.Background(), []string{workspace}, now)
	if !snap.Complete {
		t.Fatalf("scopes=%+v", snap.Scopes)
	}
	if snap.AgentProduct != "" || snap.SourceScope != SharedScope {
		t.Fatalf("snapshot attribution = (%q, %q)", snap.AgentProduct, snap.SourceScope)
	}
	kinds := map[inventory.AssetType]int{}
	aliases := map[string]bool{}
	for _, asset := range snap.Assets {
		if asset.AgentProduct != "" {
			t.Fatalf("shared asset must stay unattributed: %+v", asset)
		}
		if asset.SourceScope != SharedScope+":workspace:"+workspace {
			t.Fatalf("SourceScope = %q", asset.SourceScope)
		}
		kinds[asset.AssetType]++
		evidence, err := json.Marshal(asset.Metadata)
		if err != nil || strings.Contains(strings.ToLower(string(evidence)), "secret") {
			t.Fatalf("unexpected secret in discovery metadata: %s", evidence)
		}
		alias, _ := asset.Metadata["shared_alias"].(string)
		aliases[alias] = true
		if asset.AssetType == inventory.AssetSkill && asset.ContentState != "pending_upload" {
			t.Fatalf("skill content state = %q", asset.ContentState)
		}
	}
	wantKinds := map[inventory.AssetType]int{
		inventory.AssetSkill:     2,
		inventory.AssetPrompt:    2,
		inventory.AssetHook:      2,
		inventory.AssetMCPServer: 1,
	}
	for kind, want := range wantKinds {
		if kinds[kind] != want {
			t.Fatalf("%s count = %d, want %d (all=%v)", kind, kinds[kind], want, kinds)
		}
	}
	for _, alias := range Aliases {
		if !aliases[alias] {
			t.Fatalf("alias %q not covered by fixture assets: %v", alias, aliases)
		}
	}
	if len(snap.Scopes) != 1 || snap.Scopes[0].ScopeKey != SharedScope+":workspace:"+workspace ||
		snap.Scopes[0].Kind != "project" || snap.Scopes[0].AssetCount != len(snap.Assets) {
		t.Fatalf("scopes=%+v", snap.Scopes)
	}
}

func TestDiscoverMissingSharedDirectoriesStaysComplete(t *testing.T) {
	workspace := t.TempDir()
	snap := Discover(context.Background(), []string{workspace}, time.Time{})
	if !snap.Complete || len(snap.Assets) != 0 {
		t.Fatalf("complete=%v assets=%d", snap.Complete, len(snap.Assets))
	}
	if len(snap.Scopes) != 1 || !snap.Scopes[0].Complete || snap.Scopes[0].AssetCount != 0 {
		t.Fatalf("scopes=%+v", snap.Scopes)
	}
}
