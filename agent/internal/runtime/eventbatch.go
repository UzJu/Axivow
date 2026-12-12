package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
)

var (
	// ErrUnsafeSpool 表示事件缓冲路径被拒绝：符号链接、非普通文件或属主与
	// 对应 home 不一致。调用方必须跳过并上报覆盖缺口，不能按路径继续读/截断。
	ErrUnsafeSpool = errors.New("事件缓冲文件被拒绝")
	// ErrReclaimBlocked 表示回收被只读挂载或权限阻止；调用方必须限频记录日志
	// 并写覆盖缺口，不能当作“无需回收”静默跳过。
	ErrReclaimBlocked = errors.New("事件缓冲回收被只读挂载或权限阻止")
)

// EventCursor binds an offset to the file identity, not its reusable pathname.
type EventCursor struct {
	info   os.FileInfo
	offset int64
}

type EventBatch struct {
	Records []EventRecord
	Stats   EventReadStats
	cursor  EventCursor
}

func (b *EventBatch) Cursor() EventCursor { return b.cursor }

// ReadEventBatch reads a bounded snapshot through the same handle used for
// identity checks. It requires only read access to a user's spool.
//
// 用户 spool 来自 glob，可能被替换为符号链接或属主不符的文件：读取前用
// Lstat 拒绝非普通文件，打开后再用 SameFile 确认句柄仍是同一 inode，避免
// 跟随链接读取任意文件（TOCTOU 基本防护）。
func ReadEventBatch(path string, cursor EventCursor, windowBytes int64) (*EventBatch, error) {
	before, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &EventBatch{cursor: EventCursor{}}, nil
		}
		return nil, err
	}
	if before.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: %s 是符号链接", ErrUnsafeSpool, path)
	}
	f, err := os.Open(path)
	return readEventBatch(path, f, before, err, cursor, windowBytes, false)
}

// ReadUninstallDenialFallback keeps user-controlled reads inside the profile
// and forwards only the fixed denial schema. Rotation belongs to its writer.
func ReadUninstallDenialFallback(path string, cursor EventCursor, windowBytes int64) (*EventBatch, error) {
	home := filepath.Dir(filepath.Dir(path))
	root, err := os.OpenRoot(home)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(filepath.Join(".axivow", filepath.Base(path)), os.O_RDONLY|uninstallFallbackNonblock, 0)
	batch, err := readEventBatch(path, f, nil, err, cursor, windowBytes, true)
	if batch == nil || err != nil {
		return batch, err
	}
	records := batch.Records[:0]
	for _, rec := range batch.Records {
		reason, _ := rec.Fields["reason"].(string)
		op, _ := rec.Fields["operation"].(string)
		denial := UninstallDenial{ID: rec.EventID, Reason: reason, Operation: op}
		if rec.NativeEventName == "AxivowLocalUninstallDenied" && denial.Valid() {
			safe := denial.Record()
			safe.ObservedAt = rec.ObservedAt
			records = append(records, safe)
		}
	}
	batch.Records = records
	return batch, nil
}

func readEventBatch(path string, f *os.File, before os.FileInfo, err error, cursor EventCursor, windowBytes int64, regularOnly bool) (*EventBatch, error) {
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !regularOnly {
		expected, hasExpected := expectedSpoolOwner(path)
		if err := validateSpoolInfo(before, expected, hasExpected); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if regularOnly && !info.Mode().IsRegular() {
		return nil, errors.New("uninstall denial fallback is not a regular file")
	}
	if before != nil && !os.SameFile(before, info) {
		return nil, fmt.Errorf("%w: %s 在检查后被替换", ErrUnsafeSpool, path)
	}
	offset := cursor.offset
	if cursor.info == nil || !os.SameFile(cursor.info, info) {
		offset = 0
	}
	records, next, stats, err := readEventRecordsSnapshot(f, info, offset, windowBytes)
	if err != nil {
		return nil, err
	}
	return &EventBatch{Records: records, Stats: stats, cursor: EventCursor{info, next}}, nil
}

// Reclaim is called only after durable handoff. Writers and cleanup share the
// side lock, and the identity is checked again under that lock. A read-only
// systemd home mount cannot reclaim in-process: the daemon records a reclaim
// cursor under the machine state dir and the per-user helper removes fully
// consumed .1 segments. Reclaim keeps returning ErrReclaimBlocked so a caller
// that still tries it (for example the daemon's own writable spool) cannot
// silently treat a failed cleanup as success.
func (b *EventBatch) Reclaim(path string, maxBytes int64) (bool, error) {
	rotated := strings.HasSuffix(path, eventSegmentSuffix)
	if !rotated && b.cursor.offset <= maxBytes {
		return false, nil
	}
	base := strings.TrimSuffix(path, eventSegmentSuffix)
	lock, err := lockEvent(base)
	if err != nil {
		if blocked := reclaimBlockedErr("lock", err); blocked != nil {
			return false, blocked
		}
		return false, err
	}
	defer func() { _ = unlockFile(lock); _ = lock.Close() }()
	// 锁内重新 Lstat：拒绝符号链接/非普通文件，绝不以路径截断任意目标。
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	expected, hasExpected := expectedSpoolOwner(path)
	if err := validateSpoolInfo(info, expected, hasExpected); err != nil {
		return false, err
	}
	if !os.SameFile(b.cursor.info, info) || info.Size() != b.cursor.offset {
		return false, nil
	}
	if rotated {
		err = os.Remove(path)
	} else {
		err = truncateVerifiedFile(path, info)
	}
	if err != nil {
		if blocked := reclaimBlockedErr("reclaim", err); blocked != nil {
			return false, blocked
		}
		return false, err
	}
	return true, nil
}

// truncateVerifiedFile 通过已打开句柄截断，避免路径在锁内被替换为符号链接
// 后截断到其他文件。
func truncateVerifiedFile(path string, want os.FileInfo) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(want, info) {
		return fmt.Errorf("%w: %s 不是同一普通文件", ErrUnsafeSpool, path)
	}
	return f.Truncate(0)
}

// reclaimBlockedErr 把只读文件系统/权限错误转换为可识别的 ErrReclaimBlocked；
// 其他错误返回 nil，由调用方原样返回。
func reclaimBlockedErr(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EPERM) || errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("%w: %s: %v", ErrReclaimBlocked, op, err)
	}
	return nil
}

// validateSpoolInfo 拒绝符号链接/非普通文件，并在能确定 home 属主时要求文件
// 属主一致（Unix 提供 Uid；Windows 上跳过属主比较）。
func validateSpoolInfo(info os.FileInfo, expectedUID uint64, hasExpected bool) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: 符号链接", ErrUnsafeSpool)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: 非普通文件", ErrUnsafeSpool)
	}
	if !hasExpected {
		return nil
	}
	uid, ok := spoolFileOwner(info)
	if !ok {
		return nil
	}
	if uid != expectedUID {
		return fmt.Errorf("%w: 属主 %d 与 home 属主 %d 不一致", ErrUnsafeSpool, uid, expectedUID)
	}
	return nil
}

// expectedSpoolOwner 从 `<home>/.axivow/events.jsonl` 形状推导期望属主：
// 文件必须与该 home 目录属主一致。其他路径（守护进程自身 spool）不推导。
func expectedSpoolOwner(path string) (uint64, bool) {
	dir := filepath.Dir(path)
	if filepath.Base(dir) != ".axivow" {
		return 0, false
	}
	home, err := os.Stat(filepath.Dir(dir))
	if err != nil || !home.IsDir() {
		return 0, false
	}
	return spoolFileOwner(home)
}

// spoolFileOwner 通过反射读取 Stat_t.Uid，使该逻辑在 Windows 上无需构建标签
// 也能编译（Windows 的 Stat_t 没有 Uid 字段，返回 ok=false）。
func spoolFileOwner(info os.FileInfo) (uint64, bool) {
	sys := info.Sys()
	if sys == nil {
		return 0, false
	}
	v := reflect.ValueOf(sys)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return 0, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return 0, false
	}
	field := v.FieldByName("Uid")
	switch field.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return field.Uint(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if field.Int() < 0 {
			return 0, false
		}
		return uint64(field.Int()), true
	default:
		return 0, false
	}
}

// TruncateEventFile clears the spool file once it grows beyond maxBytes.
// 只接受普通文件：符号链接或设备文件一律拒绝，避免按路径截断任意目标。
func TruncateEventFile(path string, maxBytes int64) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s 不是普通文件", ErrUnsafeSpool, path)
	}
	if info.Size() <= maxBytes {
		return nil
	}
	if err := truncateVerifiedFile(path, info); err != nil {
		if blocked := reclaimBlockedErr("truncate", err); blocked != nil {
			return blocked
		}
		return err
	}
	return nil
}

// TruncateEventFileFullyRead clears the file only when every byte up to
// readOffset has been consumed and the file is still exactly that size. If a
// producer appended after the read, this round is skipped so unread events are
// never discarded. The lock lives in the side lock file so it stays valid
// across writer rotation.
func TruncateEventFileFullyRead(path string, maxBytes, readOffset int64) (bool, error) {
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	lock, err := lockEvent(path)
	if err != nil {
		if blocked := reclaimBlockedErr("lock", err); blocked != nil {
			return false, blocked
		}
		return false, err
	}
	defer func() { _ = unlockFile(lock); _ = lock.Close() }()
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%w: %s 不是普通文件", ErrUnsafeSpool, path)
	}
	if info.Size() <= maxBytes || info.Size() != readOffset {
		return false, nil
	}
	if err := truncateVerifiedFile(path, info); err != nil {
		if blocked := reclaimBlockedErr("truncate", err); blocked != nil {
			return false, blocked
		}
		return false, err
	}
	return true, nil
}

// DeleteEventSegmentIfFullyRead removes a rotated segment once the reader has
// consumed exactly its whole contents. It never deletes unread bytes.
func DeleteEventSegmentIfFullyRead(segment string, readOffset int64) (bool, error) {
	base := strings.TrimSuffix(segment, eventSegmentSuffix)
	if _, err := os.Lstat(segment); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	lock, err := lockEvent(base)
	if err != nil {
		if blocked := reclaimBlockedErr("lock", err); blocked != nil {
			return false, blocked
		}
		return false, err
	}
	defer func() { _ = unlockFile(lock); _ = lock.Close() }()
	info, err := os.Lstat(segment)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%w: %s 不是普通文件", ErrUnsafeSpool, segment)
	}
	if info.Size() != readOffset {
		return false, nil
	}
	if err := os.Remove(segment); err != nil {
		if blocked := reclaimBlockedErr("remove", err); blocked != nil {
			return false, blocked
		}
		return false, err
	}
	return true, nil
}
