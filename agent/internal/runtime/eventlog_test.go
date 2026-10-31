package runtime

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestEventRecordNativeIDsRoundTrip 断言原生产品 ID 与 schema 版本经 spool
// 序列化后不丢失，未提供的字段保持为空。
func TestEventRecordNativeIDsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	want := EventRecord{
		EventID:             "evt-1",
		NativeEventName:     "PreToolUse",
		AgentProduct:        "codex",
		Surface:             "cli",
		NativeSessionID:     "sess-1",
		SessionSource:       "native",
		NativeAgentID:       "agent-1",
		NativeToolID:        "call-1",
		NativeSchemaVersion: "schema-1",
		Fields:              map[string]any{"tool_name": "Bash"},
		ObservedAt:          time.Unix(0, 1700000000000000000).UTC(),
	}
	if err := AppendEventRecord(path, want); err != nil {
		t.Fatal(err)
	}
	records, _, err := ReadEventRecords(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("记录数 = %d", len(records))
	}
	got := records[0]
	if got.NativeAgentID != want.NativeAgentID || got.NativeToolID != want.NativeToolID {
		t.Fatalf("native agent/tool id = %q/%q", got.NativeAgentID, got.NativeToolID)
	}
	if got.NativeSchemaVersion != want.NativeSchemaVersion {
		t.Fatalf("native schema version = %q", got.NativeSchemaVersion)
	}
	if got.NativeSessionID != want.NativeSessionID || got.SessionSource != want.SessionSource {
		t.Fatalf("session = %q/%q", got.NativeSessionID, got.SessionSource)
	}
}

func TestTruncateEventFileFullyReadSkipsWhenNewDataAppended(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	content := []byte("{\"event_id\":\"a\"}\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	// readOffset is stale: the file has more bytes than the consumer read.
	truncated, err := TruncateEventFileFullyRead(path, 1, int64(len(content)-1))
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Fatal("存在未读字节时不得截断")
	}
	if info, _ := os.Stat(path); info.Size() != int64(len(content)) {
		t.Fatal("文件不应被修改")
	}

	truncated, err = TruncateEventFileFullyRead(path, 1, int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Fatal("全部读取且超过上限时应截断")
	}
	if info, _ := os.Stat(path); info.Size() != 0 {
		t.Fatal("截断后应为空")
	}
}

func TestTruncateEventFileFullyReadKeepsSmallFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	content := []byte("x")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	truncated, err := TruncateEventFileFullyRead(path, 1<<20, int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Fatal("未超过上限不得截断")
	}
}
