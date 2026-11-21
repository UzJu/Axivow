package runtime

import (
	"errors"
	"os"
	"strings"
	"syscall"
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
func ReadEventBatch(path string, cursor EventCursor, windowBytes int64) (*EventBatch, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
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
// systemd home mount deliberately leaves reclamation to bounded writer rotation.
func (b *EventBatch) Reclaim(path string, maxBytes int64) (bool, error) {
	rotated := strings.HasSuffix(path, eventSegmentSuffix)
	if !rotated && b.cursor.offset <= maxBytes {
		return false, nil
	}
	base := strings.TrimSuffix(path, eventSegmentSuffix)
	lock, err := lockEvent(base)
	if errors.Is(err, syscall.EROFS) || errors.Is(err, os.ErrPermission) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = unlockFile(lock); _ = lock.Close() }()
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !os.SameFile(b.cursor.info, info) || info.Size() != b.cursor.offset {
		return false, nil
	}
	if rotated {
		err = os.Remove(path)
	} else {
		err = os.Truncate(path, 0)
	}
	if errors.Is(err, syscall.EROFS) || errors.Is(err, os.ErrPermission) {
		return false, nil
	}
	return err == nil, err
}
