package runtime

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// EventRecord is the on-disk JSONL format shared by the short-lived hook
// process (writer) and the daemon (reader). It carries only scrubbed fields.
type EventRecord struct {
	EventID         string `json:"event_id"`
	NativeEventName string `json:"native_event_name"`
	AgentProduct    string `json:"agent_product"`
	ProductVersion  string `json:"product_version,omitempty"`
	AdapterVersion  string `json:"adapter_version,omitempty"`
	Surface         string `json:"surface"`
	NativeSessionID string `json:"session_id,omitempty"`
	SessionSource   string `json:"session_id_source,omitempty"`
	// NativeAgentID/NativeToolID/NativeSchemaVersion 保留产品原生标识，跨进程
	// 上报后仍可回溯到该产品的原生会话/工具调用；产品未提供时留空。
	NativeAgentID       string          `json:"native_agent_id,omitempty"`
	NativeToolID        string          `json:"native_tool_id,omitempty"`
	NativeSchemaVersion string          `json:"native_schema_version,omitempty"`
	OSUserID            string          `json:"os_user_id,omitempty"`
	AgentInstanceID     string          `json:"agent_instance_id,omitempty"`
	Fields              map[string]any  `json:"fields,omitempty"`
	Raw                 json.RawMessage `json:"raw,omitempty"`
	Coverage            []FieldCoverage `json:"field_coverage,omitempty"`
	ObservedAt          time.Time       `json:"observed_at"`
}

// AppendEventRecord appends one record to the event spool file (0600).
func AppendEventRecord(path string, rec EventRecord) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	// Hook processes for multiple sessions can append concurrently; an
	// exclusive lock keeps JSONL lines intact on every platform.
	if err := lockFile(f); err != nil {
		return err
	}
	defer unlockFile(f)
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = f.Write(data)
	return err
}

// ReadEventRecords reads records appended after offset. On a parse error the
// malformed line is skipped; offset advances past everything read.
func ReadEventRecords(path string, offset int64) ([]EventRecord, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, offset, nil
		}
		return nil, offset, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, offset, err
	}
	if info.Size() < offset {
		offset = 0 // 文件被轮转
	}
	if _, err := f.Seek(offset, 0); err != nil {
		return nil, offset, err
	}
	var records []EventRecord
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	consumed := offset
	for scanner.Scan() {
		line := scanner.Bytes()
		consumed += int64(len(line)) + 1
		var rec EventRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			continue
		}
		records = append(records, rec)
	}
	if err := scanner.Err(); err != nil {
		return records, consumed, err
	}
	return records, consumed, nil
}

// TruncateEventFile clears the spool file once it grows beyond maxBytes.
func TruncateEventFile(path string, maxBytes int64) error {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if info.Size() <= maxBytes {
		return nil
	}
	return os.Truncate(path, 0)
}

// TruncateEventFileFullyRead clears the file only when every byte up to
// readOffset has been consumed and the file is still exactly that size. If a
// producer appended after the read, this round is skipped so unread events are
// never discarded.
func TruncateEventFileFullyRead(path string, maxBytes, readOffset int64) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return false, err
	}
	defer unlockFile(f)
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if info.Size() <= maxBytes || info.Size() != readOffset {
		return false, nil
	}
	if err := f.Truncate(0); err != nil {
		return false, err
	}
	return true, nil
}
