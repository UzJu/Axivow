package spool

import (
	"bytes"
	"strings"
	"syscall"
	"testing"
)

func appendCacheTestRecord(t *testing.T, s *FileSpool) {
	t.Helper()
	payload := bytes.Repeat([]byte("a"), 100)
	if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
		t.Fatalf("AppendFunc: %v", err)
	}
}

func cacheEventKey(op string) string {
	if i := strings.IndexByte(op, ':'); i >= 0 {
		return op[:i+1] + strings.ReplaceAll(op[i+1:], "\\", "/")
	}
	return strings.ReplaceAll(op, "\\", "/")
}

func indexOfEvent(ops []string, event string) int {
	want := cacheEventKey(event)
	for i, op := range ops {
		if cacheEventKey(op) == want {
			return i
		}
	}
	return -1
}

func assertNoEvent(t *testing.T, ops []string, event string) {
	t.Helper()
	if idx := indexOfEvent(ops, event); idx >= 0 {
		t.Fatalf("缓存操作 = %v，不应出现 %s", ops, event)
	}
}

func assertSyncDropClose(t *testing.T, ops []string, path string) {
	t.Helper()
	syncIdx := indexOfEvent(ops, "sync:"+path)
	dropIdx := indexOfEvent(ops, "drop:"+path)
	closeIdx := indexOfEvent(ops, "close:"+path)
	if syncIdx < 0 || dropIdx < 0 || closeIdx < 0 || syncIdx >= dropIdx || dropIdx >= closeIdx {
		t.Fatalf("缓存操作 = %v，期望 %s 的 sync→drop→close 顺序", ops, path)
	}
}

func assertDropBeforeClose(t *testing.T, ops []string, path string) {
	t.Helper()
	dropIdx := indexOfEvent(ops, "drop:"+path)
	closeIdx := indexOfEvent(ops, "close:"+path)
	if dropIdx < 0 || closeIdx < 0 || dropIdx >= closeIdx {
		t.Fatalf("缓存操作 = %v，期望 %s 在 close 前 drop", ops, path)
	}
}

// 段写满滚转时，旧段必须在校验落盘（Sync）之后、关闭句柄前释放页缓存。
func TestRolloverDropsOldSegmentCacheAfterSync(t *testing.T) {
	fs := newFaultFS()
	opts := testOptions()
	opts.SegmentBytes = 256
	s, err := openFileSpool(fs, "/queue-roll-cache", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	appendCacheTestRecord(t, s)
	oldPath := activeSegmentPath(t, s)
	fs.clearCacheLog()

	appendCacheTestRecord(t, s)
	newPath := activeSegmentPath(t, s)
	if newPath == oldPath {
		t.Fatalf("第二条记录应触发滚段，仍在使用 %s", oldPath)
	}
	ops := fs.cacheLog()
	assertSyncDropClose(t, ops, oldPath)
	assertNoEvent(t, ops, "drop:"+newPath)
}

// ReadBatch 完整读完非活动段后必须释放该段缓存；仍在追加的活动段不释放。
func TestReadBatchDropsCompletedClosedSegmentCache(t *testing.T) {
	fs := newFaultFS()
	opts := testOptions()
	opts.SegmentBytes = 256
	s, err := openFileSpool(fs, "/queue-read-cache", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	appendCacheTestRecord(t, s)
	oldPath := activeSegmentPath(t, s)
	appendCacheTestRecord(t, s)
	activePath := activeSegmentPath(t, s)
	if activePath == oldPath {
		t.Fatalf("第二条记录应触发滚段，仍在使用 %s", oldPath)
	}
	fs.clearCacheLog()

	events, _, err := s.ReadBatch(0, 0, 0)
	if err != nil {
		t.Fatalf("ReadBatch: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("ReadBatch 返回 %d 条，期望 2", len(events))
	}
	ops := fs.cacheLog()
	assertDropBeforeClose(t, ops, oldPath)
	assertNoEvent(t, ops, "drop:"+activePath)
	if indexOfEvent(ops, "close:"+activePath) < 0 {
		t.Fatalf("缓存操作 = %v，期望关闭活动段句柄", ops)
	}
}

// ReadBatch 因数量/字节预算提前停止时，未读完的段不释放缓存。
func TestReadBatchPartialReadKeepsSegmentCache(t *testing.T) {
	fs := newFaultFS()
	opts := testOptions()
	opts.SegmentBytes = 400
	s, err := openFileSpool(fs, "/queue-partial-cache", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	appendCacheTestRecord(t, s)
	appendCacheTestRecord(t, s)
	oldPath := activeSegmentPath(t, s)
	appendCacheTestRecord(t, s)
	activePath := activeSegmentPath(t, s)
	if activePath == oldPath {
		t.Fatalf("第三条记录应触发滚段，仍在使用 %s", oldPath)
	}
	fs.clearCacheLog()

	events, _, err := s.ReadBatch(0, 1, 0)
	if err != nil {
		t.Fatalf("ReadBatch: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("ReadBatch 返回 %d 条，期望 1", len(events))
	}
	ops := fs.cacheLog()
	assertNoEvent(t, ops, "drop:"+oldPath)
	if indexOfEvent(ops, "close:"+oldPath) < 0 {
		t.Fatalf("缓存操作 = %v，期望关闭句柄", ops)
	}

	fs.clearCacheLog()
	events, _, err = s.ReadBatch(events[0].Sequence, 0, 0)
	if err != nil {
		t.Fatalf("ReadBatch 续读: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("ReadBatch 续读返回 %d 条，期望 2", len(events))
	}
	ops = fs.cacheLog()
	assertDropBeforeClose(t, ops, oldPath)
	assertNoEvent(t, ops, "drop:"+activePath)
}

// 读取段发生 I/O 错误时属于不完整读取，关闭句柄但不释放缓存。
func TestReadBatchReadErrorSkipsCacheDrop(t *testing.T) {
	fs := newFaultFS()
	opts := testOptions()
	opts.SegmentBytes = 256
	s, err := openFileSpool(fs, "/queue-read-error", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	appendCacheTestRecord(t, s)
	oldPath := activeSegmentPath(t, s)
	appendCacheTestRecord(t, s)
	fs.failNextRead(oldPath, syscall.EIO)
	fs.clearCacheLog()

	if _, _, err := s.ReadBatch(0, 0, 0); err == nil {
		t.Fatal("ReadBatch 应返回读取错误")
	}
	ops := fs.cacheLog()
	assertNoEvent(t, ops, "drop:"+oldPath)
	if indexOfEvent(ops, "close:"+oldPath) < 0 {
		t.Fatalf("缓存操作 = %v，期望错误路径关闭句柄", ops)
	}
}

// Close 刷写活动段后必须释放活动段的页缓存。
func TestCloseDropsActiveSegmentCache(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue-close-cache", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	appendCacheTestRecord(t, s)
	segPath := activeSegmentPath(t, s)
	fs.clearCacheLog()

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertSyncDropClose(t, fs.cacheLog(), segPath)
}

// 释放缓存失败不能影响滚段与写入语义。
func TestRolloverDropCacheFailureIsIgnored(t *testing.T) {
	fs := newFaultFS()
	opts := testOptions()
	opts.SegmentBytes = 256
	s, err := openFileSpool(fs, "/queue-drop-fail", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	appendCacheTestRecord(t, s)
	oldPath := activeSegmentPath(t, s)
	fs.failNextDrop(oldPath, syscall.EIO)
	fs.clearCacheLog()

	appendCacheTestRecord(t, s)
	assertSyncDropClose(t, fs.cacheLog(), oldPath)
	if s.Depth() != 2 {
		t.Fatalf("Depth = %d，期望 2", s.Depth())
	}
}

// 批量读后释放缓存失败不能影响读取结果。
func TestReadDropCacheFailureIsIgnored(t *testing.T) {
	fs := newFaultFS()
	opts := testOptions()
	opts.SegmentBytes = 256
	s, err := openFileSpool(fs, "/queue-read-drop-fail", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	appendCacheTestRecord(t, s)
	oldPath := activeSegmentPath(t, s)
	appendCacheTestRecord(t, s)
	fs.failNextDrop(oldPath, syscall.EIO)
	fs.clearCacheLog()

	events, _, err := s.ReadBatch(0, 0, 0)
	if err != nil {
		t.Fatalf("ReadBatch: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("ReadBatch 返回 %d 条，期望 2", len(events))
	}
	assertDropBeforeClose(t, fs.cacheLog(), oldPath)
}

// fsync 失败时数据未确认落盘，不得释放缓存。
func TestRolloverSyncFailureSkipsCacheDrop(t *testing.T) {
	fs := newFaultFS()
	opts := testOptions()
	opts.SegmentBytes = 256
	s, err := openFileSpool(fs, "/queue-sync-fail", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	appendCacheTestRecord(t, s)
	oldPath := activeSegmentPath(t, s)
	fs.failNextSync(oldPath, syscall.EIO)
	fs.clearCacheLog()

	payload := bytes.Repeat([]byte("a"), 100)
	if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err == nil {
		t.Fatal("滚段 fsync 失败时应返回错误")
	}
	assertNoEvent(t, fs.cacheLog(), "drop:"+oldPath)
}

// ACK 关闭并删除活动段时，必须在 sync 成功后、close 前释放缓存。
func TestAckDeleteDropsActiveSegmentCacheAfterSync(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue-ack-cache", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	appendCacheTestRecord(t, s)
	segPath := activeSegmentPath(t, s)
	fs.clearCacheLog()

	if err := s.Ack(1); err != nil {
		t.Fatalf("Ack: %v", err)
	}
	assertSyncDropClose(t, fs.cacheLog(), segPath)
}

// ACK 关闭活动段时 fsync 失败，不得释放缓存。
func TestAckDeleteSyncFailureSkipsCacheDrop(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue-ack-sync-fail", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	appendCacheTestRecord(t, s)
	segPath := activeSegmentPath(t, s)
	fs.failNextSync(segPath, syscall.EIO)
	fs.clearCacheLog()

	if err := s.Ack(1); err == nil {
		t.Fatal("ACK 删除活动段时 fsync 失败应返回错误")
	}
	ops := fs.cacheLog()
	assertNoEvent(t, ops, "drop:"+segPath)
	if indexOfEvent(ops, "close:"+segPath) < 0 {
		t.Fatalf("缓存操作 = %v，期望关闭活动段句柄", ops)
	}
}
