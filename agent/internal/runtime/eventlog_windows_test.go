//go:build windows

package runtime

import (
	"path/filepath"
	"testing"
	"time"
)

// LockFileEx needs GENERIC_READ or GENERIC_WRITE, which an O_WRONLY|O_APPEND
// handle does not have on Windows. Before that was fixed every append failed
// silently and no Hook event ever reached the spool.
func TestAppendEventRecordWritesOnWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	rec := EventRecord{
		EventID:         "win-1",
		NativeEventName: "UserPromptSubmit",
		AgentProduct:    "claude-code",
		Surface:         "cli",
		Fields:          map[string]any{"prompt": "hello"},
		ObservedAt:      time.Now().UTC(),
	}
	if err := AppendEventRecord(path, rec); err != nil {
		t.Fatalf("AppendEventRecord: %v", err)
	}
	records, offset, err := ReadEventRecords(path, 0)
	if err != nil {
		t.Fatalf("ReadEventRecords: %v", err)
	}
	if len(records) != 1 || records[0].EventID != "win-1" {
		t.Fatalf("records = %#v", records)
	}
	if offset <= 0 {
		t.Fatalf("offset = %d", offset)
	}
}
