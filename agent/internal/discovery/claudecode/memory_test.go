package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// TestDiscoverMemorySources 验证用户/项目规则、AGENTS.md、用户 CLAUDE.local.md
// 与自动记忆目录都被发现，并只记录哈希与元数据。
func TestDiscoverMemorySources(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	writeFixture(t, filepath.Join(home, ".claude", "CLAUDE.local.md"), "# user local\nsecret-memory-body-user\n")
	writeFixture(t, filepath.Join(home, ".claude", "rules", "style.md"), "# style\nsecret-memory-body-style\n")
	writeFixture(t, filepath.Join(home, ".claude", "rules", "nested", "deep.md"), "# deep\n")
	writeFixture(t, filepath.Join(ws, "AGENTS.md"), "# agents\nsecret-memory-body-agents\n")
	writeFixture(t, filepath.Join(ws, ".claude", "rules", "team.md"), "# team\nsecret-memory-body-team\n")
	writeFixture(t, filepath.Join(home, ".claude", "projects", "-tmp-demo", "memory", "MEMORY.md"), "# memory\nsecret-memory-body-auto\n")
	writeFixture(t, filepath.Join(home, ".claude", "projects", "-tmp-demo", "memory", "topic.md"), "# topic\n")

	snapshot := Discover(context.Background(), testOptions(home, ws))

	byType := map[string]inventory.Asset{}
	for _, a := range snapshot.Assets {
		if a.AssetType != inventory.AssetPrompt {
			continue
		}
		if mt, ok := a.Metadata["memory_type"].(string); ok {
			byType[mt+"/"+filepath.Base(a.SourcePath)] = a
		}
	}
	for _, want := range []string{
		"user_local/CLAUDE.local.md",
		"user_rules/style.md",
		"user_rules/deep.md",
		"project_agents/AGENTS.md",
		"project_rules/team.md",
		"auto_memory/MEMORY.md",
		"auto_memory/topic.md",
	} {
		a, ok := byType[want]
		if !ok {
			t.Fatalf("未发现记忆资产 %s；实际: %v", want, keysOf(byType))
		}
		if a.SourceHash == "" {
			t.Errorf("%s 应记录内容哈希", want)
		}
		if a.Metadata["content_uploaded"] != false {
			t.Errorf("%s content_uploaded 应为 false：%#v", want, a.Metadata)
		}
	}
	if got := byType["auto_memory/MEMORY.md"].Metadata["project_dir"]; got != "-tmp-demo" {
		t.Fatalf("自动记忆 project_dir = %#v", got)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{
		"secret-memory-body-user",
		"secret-memory-body-style",
		"secret-memory-body-agents",
		"secret-memory-body-team",
		"secret-memory-body-auto",
	} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("发现结果泄漏了记忆正文 %q", secret)
		}
	}
}

func keysOf(m map[string]inventory.Asset) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// TestDiscoverMemoryMissingIsComplete 验证没有任何记忆文件时扫描仍完整。
func TestDiscoverMemoryMissingIsComplete(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	snapshot := Discover(context.Background(), testOptions(home, ws))
	if !snapshot.Complete {
		t.Fatal("没有记忆文件不应使扫描不完整")
	}
	for _, a := range snapshot.Assets {
		if mt, ok := a.Metadata["memory_type"]; ok {
			t.Fatalf("不应产出记忆资产，得到 %v（%s）", mt, a.SourcePath)
		}
	}
}

// TestDiscoverMemoryOversizedIsIncomplete 验证超限记忆文件不读取正文，
// 但产生可解释资产并且扫描不完整。
func TestDiscoverMemoryOversizedIsIncomplete(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".claude", "CLAUDE.local.md")
	writeFixture(t, path, strings.Repeat("a", int(maxMemoryFileBytes)+1))

	snapshot := Discover(context.Background(), testOptions(home))
	if snapshot.Complete {
		t.Fatal("超限记忆文件应使扫描不完整")
	}
	a := findAsset(t, snapshot, inventory.AssetPrompt, "prompt:CLAUDE.local.md")
	if a.PermissionState != inventory.PermissionUnsupported {
		t.Fatalf("超限文件 permission_state = %s", a.PermissionState)
	}
	if a.SourceHash != "" {
		t.Fatal("超限文件不应计算内容哈希")
	}
	if _, ok := a.Metadata["reason"]; !ok {
		t.Fatal("超限文件应附带原因")
	}
}

// TestDiscoverMemoryPermissionDenied 验证不可读的 rules 目录使扫描不完整。
func TestDiscoverMemoryPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受文件权限限制，跳过")
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows chmod 不提供 Unix 不可读目录语义")
	}
	home := t.TempDir()
	rules := filepath.Join(home, ".claude", "rules")
	writeFixture(t, filepath.Join(rules, "x.md"), "# x\n")
	if err := os.Chmod(rules, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(rules, 0o755) })

	snapshot := Discover(context.Background(), testOptions(home))
	if snapshot.Complete {
		t.Fatal("rules 目录不可读时应使扫描不完整")
	}
}

// TestFileChangedWatchCoverage 验证 discovery 记录当前 FileChanged matcher
// 覆盖：被覆盖的文件标 observed，未覆盖的文件标 not_observed，且不修改配置。
func TestFileChangedWatchCoverage(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	writeFixture(t, settingsPath, `{"hooks":{"FileChanged":[{"matcher":"CLAUDE.md|settings.json","hooks":[{"type":"command","command":"AXIVOW_MANAGED_HOOK=1 /bin/axivow-agent hook --agent claude-code --event FileChanged"}]}]}}`)
	before, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(home, ".claude", "CLAUDE.md"), "# user\n")
	writeFixture(t, filepath.Join(ws, "AGENTS.md"), "# agents\n")

	snapshot := Discover(context.Background(), testOptions(home, ws))

	user := findAsset(t, snapshot, inventory.AssetPrompt, "prompt:CLAUDE.md")
	watch, ok := user.Metadata["file_changed_watch"].(map[string]any)
	if !ok {
		t.Fatalf("用户 CLAUDE.md 缺少 file_changed_watch：%#v", user.Metadata)
	}
	if watch["watched"] != true || watch["state"] != "observed" {
		t.Fatalf("CLAUDE.md 应被 FileChanged 覆盖：%#v", watch)
	}

	var agents inventory.Asset
	for _, a := range snapshot.Assets {
		if a.AssetType == inventory.AssetPrompt && filepath.Base(a.SourcePath) == "AGENTS.md" {
			agents = a
			break
		}
	}
	agentWatch, ok := agents.Metadata["file_changed_watch"].(map[string]any)
	if !ok {
		t.Fatalf("AGENTS.md 缺少 file_changed_watch：%#v", agents.Metadata)
	}
	if agentWatch["watched"] != false || agentWatch["state"] != "not_observed" {
		t.Fatalf("AGENTS.md 未被 matcher 覆盖，应标 not_observed：%#v", agentWatch)
	}

	after, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("发现过程不得修改用户 settings")
	}
}
