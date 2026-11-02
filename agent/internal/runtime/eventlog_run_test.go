package runtime

import (
	"path/filepath"
	"testing"
	"time"
)

// TestSessionRunIDSpoolRoundTrip 断言显式 run 身份写入 spool 后原样读回：
// Agent 重启重放 v2 事件时不能丢失 run，也不能换成新的。
func TestSessionRunIDSpoolRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	rec := EventRecord{
		EventID:         "run-roundtrip",
		NativeEventName: "agent/created",
		AgentProduct:    "deepseek-harness",
		Surface:         "plugin",
		NativeSessionID: "sess-1",
		SessionSource:   "native",
		SessionRunID:    "run-explicit",
		ObservedAt:      time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC),
	}
	if err := AppendEventRecord(path, rec); err != nil {
		t.Fatalf("AppendEventRecord: %v", err)
	}
	records, _, err := ReadEventRecords(path, 0)
	if err != nil {
		t.Fatalf("ReadEventRecords: %v", err)
	}
	if len(records) != 1 || records[0].SessionRunID != "run-explicit" {
		t.Fatalf("run identity lost in spool round trip: %+v", records)
	}
}

// TestEventRecordWithoutRunStaysEmpty 断言旧事件不会被补造 run。
func TestEventRecordWithoutRunStaysEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	rec := EventRecord{
		EventID: "legacy-1", NativeEventName: "SessionStart", AgentProduct: "claude-code",
		Surface: "cli", NativeSessionID: "sess-legacy", ObservedAt: time.Now().UTC(),
	}
	if err := AppendEventRecord(path, rec); err != nil {
		t.Fatalf("AppendEventRecord: %v", err)
	}
	records, _, err := ReadEventRecords(path, 0)
	if err != nil {
		t.Fatalf("ReadEventRecords: %v", err)
	}
	if len(records) != 1 || records[0].SessionRunID != "" {
		t.Fatalf("a legacy record must not gain a run id: %+v", records)
	}
}
