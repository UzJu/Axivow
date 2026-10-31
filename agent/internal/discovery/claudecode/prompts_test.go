package claudecode

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// TestDiscoveryPromptSources 验证用户/项目/legacy Prompt 来源。
func TestDiscoveryPromptSources(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	writeFixture(t, filepath.Join(home, ".claude", "CLAUDE.md"), "# user\n")
	writeFixture(t, filepath.Join(ws, "CLAUDE.md"), "# project\n")
	writeFixture(t, filepath.Join(ws, "CLAUDE.local.md"), "# local\n")
	writeFixture(t, filepath.Join(ws, ".claude", "CLAUDE.md"), "# project .claude\n")
	writeFixture(t, filepath.Join(home, ".claude", "commands", "deploy.md"), "# deploy\n")

	snapshot := Discover(context.Background(), testOptions(home, ws))
	prompts := findAssets(snapshot, inventory.AssetPrompt)
	if len(prompts) != 5 {
		t.Fatalf("Prompt 资产数 = %d，期望 5：%#v", len(prompts), prompts)
	}

	user := findAsset(t, snapshot, inventory.AssetPrompt, "prompt:CLAUDE.md")
	if user.SourceScope != scopedScope("user-prompt", home) {
		t.Fatalf("用户 Prompt scope = %q", user.SourceScope)
	}
	legacy := findAsset(t, snapshot, inventory.AssetPrompt, "command:deploy.md")
	if legacy.SourceScope != scopedScope("legacy-commands", home) {
		t.Fatalf("legacy Prompt scope = %q", legacy.SourceScope)
	}
	if legacy.Metadata["legacy"] != true || legacy.Metadata["content_uploaded"] != false {
		t.Fatalf("legacy metadata = %#v", legacy.Metadata)
	}
	if legacy.SourceHash == "" {
		t.Fatal("legacy Prompt 应记录哈希")
	}

	projectCount := 0
	for _, p := range prompts {
		if p.SourceScope == scopedScope("project-prompt", ws) {
			projectCount++
		}
	}
	if projectCount != 3 {
		t.Fatalf("项目 Prompt 数 = %d，期望 3", projectCount)
	}
}
