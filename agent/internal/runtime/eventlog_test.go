package runtime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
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

// 无法解析的 Hook 输入（如超限）必须写入 AxivowCoverageGap，而不是静默丢弃；
// detail 只描述缺口，不包含输入原文。spool 以 0600 追加。
func TestRecordCoverageGapWritesGapEvent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	err := RecordCoverageGap(path, "codex", "1.2.3", "inst-1", "oversize_hook_input", "hook stdin 超过 1 MiB 上限，未解析事件")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows 不落实 POSIX 权限位（Chmod 只影响只读位），这里只断言内容。
	if goruntime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("spool 权限 = %o，期望 600", perm)
		}
	}
	records, _, err := ReadEventRecords(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("记录数 = %d，期望 1", len(records))
	}
	rec := records[0]
	if rec.EventID == "" {
		t.Fatal("覆盖缺口事件缺少 event_id")
	}
	if rec.NativeEventName != CoverageGapEventName {
		t.Fatalf("native_event_name = %q，期望 %q", rec.NativeEventName, CoverageGapEventName)
	}
	if rec.AgentProduct != "codex" || rec.AdapterVersion != "1.2.3" || rec.AgentInstanceID != "inst-1" {
		t.Fatalf("产品/版本/实例 = %q/%q/%q", rec.AgentProduct, rec.AdapterVersion, rec.AgentInstanceID)
	}
	if rec.Fields["reason"] != "oversize_hook_input" {
		t.Fatalf("reason = %v", rec.Fields["reason"])
	}
	detail, _ := rec.Fields["detail"].(string)
	if !strings.Contains(detail, "1 MiB") {
		t.Fatalf("detail = %q，期望包含上限说明", detail)
	}
	if len(rec.Coverage) != 1 || rec.Coverage[0].State != CoverageNotCollected {
		t.Fatalf("coverage = %+v，期望单条 not_collected", rec.Coverage)
	}
	if rec.ObservedAt.IsZero() {
		t.Fatal("缺少 observed_at")
	}
}

// 没有 spool 路径或 reason 时是显式 no-op：不创建文件、不返回错误。
func TestRecordCoverageGapSkipsWithoutSpoolOrReason(t *testing.T) {
	if err := RecordCoverageGap("", "codex", "v1", "inst-1", "oversize_hook_input", "d"); err != nil {
		t.Fatalf("空 spool 应 no-op，得到 %v", err)
	}
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if err := RecordCoverageGap(path, "codex", "v1", "inst-1", "", "d"); err != nil {
		t.Fatalf("空 reason 应 no-op，得到 %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("no-op 不应创建文件，stat err = %v", err)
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

// TestAppendEventRecordFromConcurrentProducers pins the cross-platform write
// path: concurrent hook processes append whole JSONL lines under an exclusive
// lock. On Windows the handle must be opened read-write or LockFileEx fails.
func TestAppendEventRecordFromConcurrentProducers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	const producers = 20
	var wg sync.WaitGroup
	errs := make(chan error, producers)
	for i := 0; i < producers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			errs <- AppendEventRecord(path, EventRecord{
				EventID:         fmt.Sprintf("evt-%d", n),
				NativeEventName: "probe",
				AgentProduct:    "test",
				Surface:         "cli",
				ObservedAt:      time.Now().UTC(),
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := 0
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec EventRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("line %d is not whole JSON: %v (%q)", lines, err, line)
		}
		lines++
	}
	if lines != producers {
		t.Fatalf("lines = %d, want %d", lines, producers)
	}
}
