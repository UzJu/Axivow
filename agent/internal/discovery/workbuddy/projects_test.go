package workbuddy

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestProjectRootsFromTranscriptCWD(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	root := filepath.Join(home, ".workbuddy")
	writeFixture(t, filepath.Join(root, "projects", "-Users-demo-project", "session-0001.jsonl"),
		"{\"type\":\"summary\"}\n"+mustJSONLine(t, map[string]string{"cwd": project})+"\n")
	writeFixture(t, filepath.Join(project, ".codebuddy", "CODEBUDDY.md"), "# 项目指令\n")

	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("合法会话记录不应使快照不完整")
	}
	key := "workbuddy:prompt:" + shortFingerprint(project) + "/.codebuddy/CODEBUDDY.md"
	if _, ok := findAssetOptional(snap, inventory.AssetPrompt, key); !ok {
		t.Fatalf("未从会话 cwd 反推项目根 %s: %+v", project, snap.Assets)
	}
}

func TestProjectRootsIgnoreMissingCWD(t *testing.T) {
	home := t.TempDir()
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	writeFixture(t, filepath.Join(home, ".workbuddy", "projects", "p", "session.jsonl"),
		mustJSONLine(t, map[string]string{"cwd": missing})+"\n")

	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("cwd 指向不存在目录不属于读取失败")
	}
	for _, a := range snap.Assets {
		if a.AssetType == inventory.AssetPrompt {
			t.Fatalf("不存在的 cwd 不应产生项目 Prompt 资产: %+v", a)
		}
	}
}

func TestFirstTranscriptCWDStopsAtFirstRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	first := t.TempDir()
	second := t.TempDir()
	content := mustJSONLine(t, map[string]string{"cwd": first}) + "\n" + mustJSONLine(t, map[string]string{"cwd": second}) + "\n"
	writeFixture(t, path, content)

	cwd, found, err := firstTranscriptCWD(path)
	if err != nil || !found {
		t.Fatalf("firstTranscriptCWD = %q, %v, %v", cwd, found, err)
	}
	if cwd != first {
		t.Fatalf("应返回首个 cwd %q，实际 %q", first, cwd)
	}
}

func TestMergeWorkspacesDropsHomeAndDuplicates(t *testing.T) {
	home := t.TempDir()
	got := mergeWorkspaces(home, []string{home, "/tmp/a", "/tmp/a"}, []string{"/tmp/b"})
	if len(got) != 2 || got[0] != "/tmp/a" || got[1] != "/tmp/b" {
		t.Fatalf("mergeWorkspaces = %#v", got)
	}
}

func mustJSONLine(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
