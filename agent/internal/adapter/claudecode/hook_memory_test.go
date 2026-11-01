package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestNormalizeInstructionsLoadedFields 验证 InstructionsLoaded 的记忆字段
// 进入标准化字段，未知字段仍保留在原始载荷。
func TestNormalizeInstructionsLoadedFields(t *testing.T) {
	input := `{
		"hook_event_name":"InstructionsLoaded",
		"session_id":"s1",
		"file_path":"/repo/CLAUDE.md",
		"memory_type":"project",
		"load_reason":"session_start",
		"globs":["**/*.md","docs/**"],
		"trigger_file_path":"/repo/AGENTS.md",
		"parent_file_path":"/repo/.claude/CLAUDE.md",
		"unknown_future_field":{"kept":true}
	}`
	var event HookEvent
	if err := json.Unmarshal([]byte(input), &event); err != nil {
		t.Fatal(err)
	}
	fields := normalize(event).Fields
	for key, want := range map[string]any{
		"file_path":         "/repo/CLAUDE.md",
		"memory_type":       "project",
		"load_reason":       "session_start",
		"trigger_file_path": "/repo/AGENTS.md",
		"parent_file_path":  "/repo/.claude/CLAUDE.md",
	} {
		if got := fields[key]; got != want {
			t.Errorf("字段 %s = %#v，期望 %#v", key, got, want)
		}
	}
	globs, ok := fields["globs"].([]any)
	if !ok || len(globs) != 2 || globs[0] != "**/*.md" {
		t.Fatalf("globs = %#v", fields["globs"])
	}
}

// TestNormalizeFileChangedFields 验证 FileChanged 的 event/directory 字段。
func TestNormalizeFileChangedFields(t *testing.T) {
	var event HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"FileChanged","session_id":"s1","file_path":"/repo/CLAUDE.md","event":"change","directory":"/repo"}`), &event); err != nil {
		t.Fatal(err)
	}
	fields := normalize(event).Fields
	if fields["event"] != "change" {
		t.Fatalf("event = %#v", fields["event"])
	}
	if fields["directory"] != "/repo" {
		t.Fatalf("directory = %#v", fields["directory"])
	}
	if fields["file_path"] != "/repo/CLAUDE.md" {
		t.Fatalf("file_path = %#v", fields["file_path"])
	}
}

// TestHookMemoryEventCoverageAndHash 验证记忆事件补充文件哈希、字段缺失
// 记录 not_collected 覆盖，且 spool 不含记忆正文。
func TestHookMemoryEventCoverageAndHash(t *testing.T) {
	dir := t.TempDir()
	memoryPath := filepath.Join(dir, "CLAUDE.md")
	body := "# Memory\nsecret-memory-content-xyz\n"
	if err := os.WriteFile(memoryPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	input := `{"hook_event_name":"InstructionsLoaded","session_id":"s1","file_path":` + quoteJSON(memoryPath) + `}`
	_, records := runHookWithSpool(t, runtime.DefaultObservePolicy(), input)

	if len(records) == 0 {
		t.Fatal("记忆事件应写入 spool")
	}
	fields := records[0].Fields
	sum := sha256.Sum256([]byte(body))
	if fields["file_hash"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("file_hash = %#v，期望文件内容 SHA-256", fields["file_hash"])
	}
	if fields["file_hash_state"] != "observed" {
		t.Fatalf("file_hash_state = %#v", fields["file_hash_state"])
	}

	states := map[string]runtime.CoverageState{}
	for _, c := range records[0].Coverage {
		states[c.Path] = c.State
	}
	if states["file_path"] != runtime.CoverageObserved {
		t.Fatalf("file_path 覆盖 = %q", states["file_path"])
	}
	if states["file_hash"] != runtime.CoverageObserved {
		t.Fatalf("file_hash 覆盖 = %q", states["file_hash"])
	}
	for _, missing := range []string{"memory_type", "load_reason", "globs", "trigger_file_path", "parent_file_path"} {
		if states[missing] != runtime.CoverageNotCollected {
			t.Errorf("缺失字段 %s 覆盖 = %q，期望 not_collected", missing, states[missing])
		}
	}

	recordJSON, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(recordJSON), "secret-memory-content-xyz") {
		t.Fatal("spool 记录泄漏了记忆正文")
	}
}

// TestHookFileChangedMissingFileHash 验证不可读文件不阻塞 Hook，并记录
// file_hash not_collected。
func TestHookFileChangedMissingFileHash(t *testing.T) {
	input := `{"hook_event_name":"FileChanged","session_id":"s1","file_path":"/nonexistent/CLAUDE.md","event":"change"}`
	_, records := runHookWithSpool(t, runtime.DefaultObservePolicy(), input)
	if len(records) == 0 {
		t.Fatal("FileChanged 事件应写入 spool")
	}
	if records[0].Fields["file_hash_state"] != "not_collected" {
		t.Fatalf("file_hash_state = %#v", records[0].Fields["file_hash_state"])
	}
	states := map[string]runtime.CoverageState{}
	for _, c := range records[0].Coverage {
		states[c.Path] = c.State
	}
	if states["file_hash"] != runtime.CoverageNotCollected {
		t.Fatalf("file_hash 覆盖 = %q，期望 not_collected", states["file_hash"])
	}
	if states["event"] != runtime.CoverageObserved {
		t.Fatalf("event 覆盖 = %q", states["event"])
	}
}

func quoteJSON(value string) string {
	b, _ := json.Marshal(value)
	return string(b)
}
