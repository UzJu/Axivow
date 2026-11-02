package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestReadEventRecordsKeepsPartialLine 断言并发 append 时文件末尾的半行不被
// 消费：否则重启重放会永久丢失该事件，v2 的稳定身份也就无法证明。
func TestReadEventRecordsKeepsPartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	first := EventRecord{
		EventID: "evt-1", NativeEventName: "agent/created",
		AgentProduct: "deepseek-harness", Surface: "plugin",
		NativeSessionID: "s1", SessionRunID: "run-1", ObservedAt: time.Now().UTC(),
	}
	if err := AppendEventRecord(path, first); err != nil {
		t.Fatalf("AppendEventRecord: %v", err)
	}
	second := first
	second.EventID = "evt-2"
	line, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	half := len(line) / 2
	appendRaw := func(text string) {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(text); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	appendRaw(string(line[:half]))

	records, consumed, err := ReadEventRecords(path, 0)
	if err != nil {
		t.Fatalf("ReadEventRecords: %v", err)
	}
	if len(records) != 1 || records[0].EventID != "evt-1" {
		t.Fatalf("complete records = %+v", records)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if consumed >= info.Size() {
		t.Fatalf("partial line must stay unconsumed: consumed=%d size=%d", consumed, info.Size())
	}

	// 写完后半行与换行后，从同一 offset 应读出第二条，身份不变。
	appendRaw(string(line[half:]) + "\n")
	records, _, err = ReadEventRecords(path, consumed)
	if err != nil {
		t.Fatalf("ReadEventRecords(after): %v", err)
	}
	if len(records) != 1 || records[0].EventID != "evt-2" || records[0].SessionRunID != "run-1" {
		t.Fatalf("finished record = %+v", records)
	}
}
