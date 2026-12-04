package runtime

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CoverageGapEventName 是覆盖缺口事件的合成原生事件名。它与各 adapter 在
// 解析失败时写入的事件同名，便于消费端统一处理。
const CoverageGapEventName = "AxivowCoverageGap"

const (
	// EventSegmentHardMaxBytes 是写者侧活动段硬上限。hook 进程没有配置对象，
	// 因此该上限不来自 YAML；state.event_file_max_bytes 只控制读者侧回收阈值，
	// 校验时不得大于此值。
	EventSegmentHardMaxBytes int64 = 8 << 20
	// eventSegmentSuffix 是上一段后缀；事件文件最多保留「活动段 + 上一段」。
	eventSegmentSuffix = ".1"
	// eventLockSuffix 是独立锁文件后缀。锁不能放在数据文件上：rename 之后
	// 两个写者会分别锁住新旧 inode。
	eventLockSuffix = ".lock"
	// stalePartialGrace 之后仍无换行的尾部字节视为崩溃残留，跳过并上报。
	stalePartialGrace = 60 * time.Second
	// eventReadChunkBytes 是流式读取的缓冲大小，限制单次读取的内存。
	eventReadChunkBytes = 64 << 10
)

// EventRecord is the on-disk JSONL format shared by the short-lived hook
// process (writer) and the daemon (reader). It carries only scrubbed fields.
type EventRecord struct {
	EventID         string       `json:"event_id"`
	NativeEventName string       `json:"native_event_name"`
	AgentProduct    string       `json:"agent_product"`
	ProductVersion  string       `json:"product_version,omitempty"`
	VersionSource   string       `json:"version_source,omitempty"`
	LaunchImage     *LaunchImage `json:"launch_image,omitempty"`
	AdapterVersion  string       `json:"adapter_version,omitempty"`
	Surface         string       `json:"surface"`
	NativeSessionID string       `json:"session_id,omitempty"`
	SessionSource   string       `json:"session_id_source,omitempty"`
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

// EventSegmentPaths 返回按消费顺序排列的段路径：先上一段，再活动段。
func EventSegmentPaths(path string) []string {
	return []string{path + eventSegmentSuffix, path}
}

// AppendEventRecord appends one record to the event spool file (0600).
//
// 写者自己保证硬上限：活动段超过 EventSegmentHardMaxBytes 时在锁内轮转，
// 因此 daemon 停机或离线模式下文件也不会无界增长。
func AppendEventRecord(path string, rec EventRecord) error {
	return appendEventRecord(path, rec, EventSegmentHardMaxBytes)
}

func eventLockPath(path string) string { return path + eventLockSuffix }

// lockEvent 打开并独占锁住事件文件的独立锁文件。
//
// 锁文件可能由 root daemon 或用户级 hook 进程先创建，两者必须都能打开并
// 加锁；新建时显式放宽写权限（目录本身 0700，锁文件不含任何数据）。
func lockEvent(path string) (*os.File, error) {
	lockPath := eventLockPath(path)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if info, statErr := f.Stat(); statErr == nil && info.Mode().Perm() != 0o666 {
		// 兼容旧版本创建的 0600 锁文件：否则另一 uid（root daemon 或用户级
		// hook）无法打开它加锁。
		_ = f.Chmod(0o666)
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func newGapID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "gap-" + hex.EncodeToString(b)
}

// rotateIfNeededLocked 在持有事件锁时把超限活动段滚动为上一段。调用方必须
// 已持锁；轮转保证段边界落在记录边界。
func rotateIfNeededLocked(path string, segmentMaxBytes int64) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() <= segmentMaxBytes {
		return nil
	}
	// 上一段先删除再改名：只保留两段，顺序固定为 .1 → 活动段。
	// 删除失败不影响 Unix 的覆盖式 rename；若 rename 也失败则回退截断。
	_ = os.Remove(path + eventSegmentSuffix)
	renameErr := os.Rename(path, path+eventSegmentSuffix)
	if renameErr == nil {
		return nil
	}
	if truncated := os.Truncate(path, 0); truncated != nil {
		return fmt.Errorf("轮转失败且截断失败: rename=%v truncate=%w", renameErr, truncated)
	}
	// 截断回退丢掉了未读数据：在锁内立即写一条缺口记录，让丢弃可观测。
	gap := EventRecord{
		EventID:         newGapID(),
		NativeEventName: CoverageGapEventName,
		AgentProduct:    "axivow",
		AdapterVersion:  "core",
		Surface:         "cli",
		Fields: map[string]any{
			"reason":          "event_file_rotation_truncated",
			"bytes_discarded": info.Size(),
		},
		ObservedAt: time.Now().UTC(),
	}
	data, err := json.Marshal(gap)
	if err != nil {
		return err
	}
	f, err := openEventLogForAppend(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}

func appendEventRecord(path string, rec EventRecord, segmentMaxBytes int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := lockEvent(path)
	if err != nil {
		return fmt.Errorf("锁定事件 spool: %w", err)
	}
	defer func() { _ = unlockFile(lock); _ = lock.Close() }()
	if segmentMaxBytes > 0 {
		if err := rotateIfNeededLocked(path, segmentMaxBytes); err != nil {
			return fmt.Errorf("轮转事件 spool: %w", err)
		}
	}
	f, err := openEventLogForAppend(path)
	if err != nil {
		return fmt.Errorf("打开事件 spool: %w", err)
	}
	defer f.Close()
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
// and oversize lines are consumed and counted in the returned skipped bytes.
func ReadEventRecords(path string, offset int64) ([]EventRecord, int64, error) {
	records, next, _, err := ReadEventRecordsWindow(path, offset, 0)
	return records, next, err
}

// EventReadStats 分类统计一次读取中没有产出记录的数据。调用方必须把非零
// 计数作为覆盖缺口上报，不能静默丢弃。
type EventReadStats struct {
	// WindowSkippedBytes 是尾窗读取跳过、seek 到窗口起点后的字节数（含被
	// 丢弃的半个首行）。
	WindowSkippedBytes int64
	// OversizeLines/OversizeBytes 是超过单行上限、被整行消费但未解析的行。
	OversizeLines int
	OversizeBytes int64
	// MalformedLines/MalformedBytes 是完整行但 JSON 解析失败的行。
	MalformedLines int
	MalformedBytes int64
	// StalePartialBytes 是超过宽限期的文件尾部残行字节数。
	StalePartialBytes int64
}

// SkippedBytes 返回本次读取未产出记录的字节总量。
func (s EventReadStats) SkippedBytes() int64 {
	return s.WindowSkippedBytes + s.OversizeBytes + s.MalformedBytes + s.StalePartialBytes
}

// Empty 表示本次读取没有缺口。
func (s EventReadStats) Empty() bool {
	return s.WindowSkippedBytes == 0 && s.OversizeLines == 0 &&
		s.MalformedLines == 0 && s.StalePartialBytes == 0
}

// ReadEventRecordsWindow 流式读取记录，不再整文件 ReadAll。
//
// offset==0 且文件大于 windowBytes 时只读尾部窗口：seek 到 size-windowBytes，
// 丢弃到第一个换行为止（可能是半条记录）。返回的 skipped 是本次未产出记录
// 的字节总量（窗口跳过 + 超长行 + 坏 JSON 行 + 过期残行），调用方必须把它
// 作为覆盖缺口上报；需要按原因分类时用 ReadEventRecordsWindowStats。
// windowBytes<=0 表示不限制窗口。
func ReadEventRecordsWindow(path string, offset, windowBytes int64) ([]EventRecord, int64, int64, error) {
	records, next, stats, err := ReadEventRecordsWindowStats(path, offset, windowBytes)
	return records, next, stats.SkippedBytes(), err
}

// ReadEventRecordsWindowStats 与 ReadEventRecordsWindow 语义相同，但返回按
// 原因分类的缺口统计，供调用方上报 reason 与各类计数。
func ReadEventRecordsWindowStats(path string, offset, windowBytes int64) ([]EventRecord, int64, EventReadStats, error) {
	var stats EventReadStats
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, offset, stats, nil
		}
		return nil, offset, stats, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, offset, stats, err
	}
	return readEventRecordsSnapshot(f, info, offset, windowBytes)
}

func readEventRecordsSnapshot(f *os.File, info os.FileInfo, offset, windowBytes int64) ([]EventRecord, int64, EventReadStats, error) {
	var stats EventReadStats
	if info.Size() < offset {
		offset = 0 // 文件被轮转或截断
	}
	if offset == 0 && windowBytes > 0 && info.Size() > windowBytes {
		stats.WindowSkippedBytes = info.Size() - windowBytes
		offset = stats.WindowSkippedBytes
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, offset, stats, err
	}
	br := bufio.NewReaderSize(io.LimitReader(f, info.Size()-offset), eventReadChunkBytes)
	consumed := offset
	if stats.WindowSkippedBytes > 0 {
		// 窗口起点通常落在记录中间：丢弃到第一个换行，避免把半条记录当完整行。
		n, found := discardPartialLine(br)
		stats.WindowSkippedBytes += n
		consumed += n
		if !found {
			return nil, consumed, stats, nil
		}
	}
	var records []EventRecord
	var line []byte
	var partial int64
	oversize := false
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 {
			consumed += int64(len(chunk))
			partial += int64(len(chunk))
			if oversize || int64(len(line))+int64(len(chunk)) > maxEventLineBytes+1 {
				oversize = true
				line = line[:0]
			} else {
				line = append(line, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return nil, offset, EventReadStats{}, err
			}
			// 尾部半行：超过宽限期视为崩溃残留，跳过并计入缺口；
			// 否则回退到行首，留给下一次追加补齐（不计缺口）。
			if partial > 0 && time.Since(info.ModTime()) > stalePartialGrace {
				stats.StalePartialBytes += partial
				return records, consumed, stats, nil
			}
			return records, consumed - partial, stats, nil
		}
		lineBytes := partial
		partial = 0
		trimmed := bytes.TrimSpace(line)
		switch {
		case oversize:
			stats.OversizeLines++
			stats.OversizeBytes += lineBytes
		case len(trimmed) == 0:
			// 空行不含数据，不计缺口。
		default:
			var rec EventRecord
			if err := json.Unmarshal(trimmed, &rec); err != nil {
				stats.MalformedLines++
				stats.MalformedBytes += lineBytes
			} else {
				records = append(records, rec)
			}
		}
		line = line[:0]
		oversize = false
	}
}

// discardPartialLine 丢弃到第一个换行为止的字节，返回丢弃字节数与是否找到换行。
func discardPartialLine(br *bufio.Reader) (int64, bool) {
	var n int64
	for {
		chunk, err := br.ReadSlice('\n')
		n += int64(len(chunk))
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return n, false
		}
		return n, true
	}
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
// never discarded. The lock lives in the side lock file so it stays valid
// across writer rotation.
func TruncateEventFileFullyRead(path string, maxBytes, readOffset int64) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	lock, err := lockEvent(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = unlockFile(lock); _ = lock.Close() }()
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if info.Size() <= maxBytes || info.Size() != readOffset {
		return false, nil
	}
	if err := os.Truncate(path, 0); err != nil {
		return false, err
	}
	return true, nil
}

// DeleteEventSegmentIfFullyRead removes a rotated segment once the reader has
// consumed exactly its whole contents. It never deletes unread bytes.
func DeleteEventSegmentIfFullyRead(segment string, readOffset int64) (bool, error) {
	base := strings.TrimSuffix(segment, eventSegmentSuffix)
	if _, err := os.Stat(segment); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	lock, err := lockEvent(base)
	if err != nil {
		return false, err
	}
	defer func() { _ = unlockFile(lock); _ = lock.Close() }()
	info, err := os.Stat(segment)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if info.Size() != readOffset {
		return false, nil
	}
	if err := os.Remove(segment); err != nil {
		return false, err
	}
	return true, nil
}
