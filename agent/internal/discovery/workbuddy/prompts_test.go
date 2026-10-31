package workbuddy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestProjectPromptsFindFilesAndDoNotReadMemoryContent(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	writeFixture(t, filepath.Join(ws, ".codebuddy", "CODEBUDDY.md"), "# 项目指令\n")
	writeFixture(t, filepath.Join(ws, "CODEBUDDY.md"), "# 根指令\n")
	writeFixture(t, filepath.Join(ws, "AGENTS.md"), "# AGENTS\n")
	writeFixture(t, filepath.Join(ws, ".codebuddy", "rules", "a", "b.md"), "# Rule\n")
	writeFixture(t, filepath.Join(ws, ".codebuddy", "commands", "cmd.sh"), "echo hi\n")
	writeFixture(t, filepath.Join(ws, ".codebuddy", "agents", "helper.md"), "# Helper\n")
	writeFixture(t, filepath.Join(ws, "SOUL.md"), "soul-secret-body\n")
	writeFixture(t, filepath.Join(home, ".workbuddy", "MEMORY.md"), "memory-secret-body\n")

	snap := Discover(context.Background(), testOptions(home, ws))
	if !snap.Complete {
		t.Fatal("正常 Prompt 文件不应使快照不完整")
	}
	fingerprint := shortFingerprint(ws)
	for _, key := range []string{
		"workbuddy:prompt:" + fingerprint + "/.codebuddy/CODEBUDDY.md",
		"workbuddy:prompt:" + fingerprint + "/CODEBUDDY.md",
		"workbuddy:prompt:" + fingerprint + "/AGENTS.md",
		"workbuddy:prompt:" + fingerprint + "/rules/a/b.md",
		"workbuddy:prompt:" + fingerprint + "/commands/cmd.sh",
		"workbuddy:prompt:" + fingerprint + "/.codebuddy/agents/helper.md",
		"workbuddy:prompt:" + fingerprint + "/SOUL.md",
	} {
		if _, ok := findAssetOptional(snap, inventory.AssetPrompt, key); !ok {
			t.Fatalf("未发现 Prompt %s: %+v", key, snap.Assets)
		}
	}

	soul := findAsset(t, snap, inventory.AssetPrompt, "workbuddy:prompt:"+fingerprint+"/SOUL.md")
	if soul.Metadata["content_read"] != false {
		t.Fatalf("SOUL.md 不应被读取: %+v", soul.Metadata)
	}
	if soul.SourceHash != "" {
		t.Fatalf("SOUL.md 不应计算内容哈希: %q", soul.SourceHash)
	}
	if size, ok := soul.Metadata["size_bytes"].(int64); !ok || size <= 0 {
		t.Fatalf("SOUL.md size_bytes = %+v", soul.Metadata["size_bytes"])
	}

	memoryKey := "workbuddy:prompt:" + shortFingerprint(filepath.Join(home, ".workbuddy")) + "/MEMORY.md"
	memory := findAsset(t, snap, inventory.AssetPrompt, memoryKey)
	if memory.Metadata["content_read"] != false {
		t.Fatalf("MEMORY.md 不应被读取: %+v", memory.Metadata)
	}

	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"soul-secret-body", "memory-secret-body"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("发现结果泄漏了内存文件正文 %q", secret)
		}
	}
}

func TestPromptReadFailureMarksIncomplete(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	// 用目录占据 CODEBUDDY.md 路径，使读取返回非 NotExist 错误。
	if err := os.MkdirAll(filepath.Join(ws, ".codebuddy", "CODEBUDDY.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	snap := Discover(context.Background(), testOptions(home, ws))
	if snap.Complete {
		t.Fatal("Prompt 路径存在但不可读取时应标记不完整")
	}
}
