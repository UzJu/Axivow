package runtime

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// CoverageGapEventName 是覆盖缺口事件的合成原生事件名。它与各 adapter 在
// 解析失败时写入的事件同名，便于消费端统一处理。
const CoverageGapEventName = "AxivowCoverageGap"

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
	// SessionRunID 是来源显式给出的 run 身份（bridge v2 ctx.run_id）。
	// 写入、离线追加与上传都必须原样保留。
	SessionRunID string `json:"session_run_id,omitempty"`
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
	f, err := openEventLogForAppend(path)
	if err != nil {
		return fmt.Errorf("打开事件 spool: %w", err)
	}
	defer f.Close()
	// Hook processes for multiple sessions can append concurrently; an
	// exclusive lock keeps JSONL lines intact on every platform.
	if err := lockFile(f); err != nil {
		return fmt.Errorf("锁定事件 spool: %w", err)
	}
	defer unlockFile(f)
	// Windows opens the spool without O_APPEND (see eventlog_append_windows.go),
	// so position at the current end while the exclusive lock is held. On Unix
	// O_APPEND makes the write itself append regardless of the offset.
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return fmt.Errorf("定位事件 spool 末尾: %w", err)
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if _, err = f.Write(data); err != nil {
		return fmt.Errorf("写入事件 spool: %w", err)
	}
	return nil
}

// RecordCoverageGap appends one explicit AxivowCoverageGap event (0600, append).
// The hook entry point and adapters use it when a payload is never assessed at
// all — for example an oversize stdin rejected before parsing — so the gap is
// reported instead of the event being silently dropped. detail carries only a
// short machine-readable summary; it must never contain the original payload.
// An empty spool path or reason is a no-op.
func RecordCoverageGap(spoolPath, product, adapterVersion, instanceID, reason, detail string) error {
	if spoolPath == "" || reason == "" {
		return nil
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	rec := EventRecord{
		EventID:         hex.EncodeToString(b),
		NativeEventName: CoverageGapEventName,
		AgentProduct:    product,
		AdapterVersion:  adapterVersion,
		Surface:         DetectSurfaceFor(product),
		OSUserID:        OSUserID(),
		AgentInstanceID: instanceID,
		Fields: map[string]any{
			"reason": reason,
			"detail": detail,
		},
		Coverage: []FieldCoverage{{
			Path: "native_payload", State: CoverageNotCollected, Reason: reason,
		}},
		ObservedAt: time.Now().UTC(),
	}
	return AppendEventRecord(spoolPath, rec)
}

// maxEventLineBytes 与旧 scanner 的 2 MiB 上限一致；超长行仍被消费，
// 只是不解析，避免永久阻塞后续事件。
const maxEventLineBytes = 2 * 1024 * 1024

// ReadEventRecords reads records appended after offset. A trailing line
// without a newline is a concurrent append still in progress and is NOT
// consumed: the next read must see the complete line. Malformed complete lines
// and oversize lines are consumed and skipped.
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
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, offset, err
	}
	var records []EventRecord
	consumed := offset
	for {
		end := bytes.IndexByte(data, '\n')
		if end < 0 {
			// 剩余字节没有换行：可能是尚未写完的半行。
			break
		}
		line := data[:end]
		data = data[end+1:]
		consumed += int64(end) + 1
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if len(line) > maxEventLineBytes {
			continue
		}
		var rec EventRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			continue
		}
		records = append(records, rec)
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
