package spool

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

// 重启恢复会完整扫描每个段文件；只有完整扫描成功的非活动段释放页缓存。
func TestOpenRecoveryDropsOnlyClosedSegmentCaches(t *testing.T) {
	fs := newFaultFS()
	opts := testOptions()
	opts.SegmentBytes = 256
	s, err := openFileSpool(fs, "/queue-recover-cache", opts)
	if err != nil {
		t.Fatal(err)
	}
	appendCacheTestRecord(t, s)
	firstPath := activeSegmentPath(t, s)
	appendCacheTestRecord(t, s)
	secondPath := activeSegmentPath(t, s)
	if firstPath == secondPath {
		t.Fatalf("第二条记录应触发滚段，仍在使用 %s", firstPath)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	fs.clearCacheLog()

	reopened, err := openFileSpool(fs, "/queue-recover-cache", opts)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	ops := fs.cacheLog()
	assertDropBeforeClose(t, ops, firstPath)
	assertNoEvent(t, ops, "drop:"+secondPath)
}

// 扫描被取消属于不完整读取，关闭句柄但不释放缓存。
func TestScanSegmentCancelSkipsCacheDrop(t *testing.T) {
	fs := newFaultFS()
	path := "/queue-scan/cancel.log"
	if err := fs.WriteFileForTest(path, legacyLogFrames(t, 1)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fs.clearCacheLog()

	if _, _, err := scanSegmentFrames(ctx, fs, path, 1, false, false, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v，期望 context.Canceled", err)
	}
	ops := fs.cacheLog()
	assertNoEvent(t, ops, "drop:"+path)
	if indexOfEvent(ops, "close:"+path) < 0 {
		t.Fatalf("缓存操作 = %v，期望关闭句柄", ops)
	}
}

// 扫描中的真实读取错误属于不完整读取，返回错误、关闭句柄但不释放缓存。
func TestScanSegmentReadErrorSkipsCacheDrop(t *testing.T) {
	fs := newFaultFS()
	path := "/queue-scan/read.log"
	if err := fs.WriteFileForTest(path, legacyLogFrames(t, 1)); err != nil {
		t.Fatal(err)
	}
	fs.failNextRead(path, syscall.EIO)
	fs.clearCacheLog()

	if _, _, err := scanSegment(fs, path, 1, false); !errors.Is(err, syscall.EIO) {
		t.Fatalf("err = %v，期望 EIO", err)
	}
	ops := fs.cacheLog()
	assertNoEvent(t, ops, "drop:"+path)
	if indexOfEvent(ops, "close:"+path) < 0 {
		t.Fatalf("缓存操作 = %v，期望关闭句柄", ops)
	}
}

// 活动段恢复扫描遇到读取错误时不得截断文件。
func TestScanSegmentReadErrorDoesNotTruncateActiveSegment(t *testing.T) {
	fs := newFaultFS()
	if err := fs.MkdirAll("/queue-scan", 0o700); err != nil {
		t.Fatal(err)
	}
	path := "/queue-scan/active.log"
	data := legacyLogFrames(t, 2)
	if err := fs.WriteFileForTest(path, data); err != nil {
		t.Fatal(err)
	}
	fs.failNextRead(path, syscall.EIO)
	fs.clearCacheLog()

	if _, _, err := scanSegment(fs, path, 1, true); !errors.Is(err, syscall.EIO) {
		t.Fatalf("err = %v，期望 EIO", err)
	}
	if got := fs.RawForTest(path); !bytes.Equal(got, data) {
		t.Fatalf("读取错误不应截断活动段: 原 %d 字节，现 %d 字节", len(data), len(got))
	}
	ops := fs.cacheLog()
	assertNoEvent(t, ops, "drop:"+path)
	assertNoEvent(t, ops, "sync:"+path)
	if indexOfEvent(ops, "close:"+path) < 0 {
		t.Fatalf("缓存操作 = %v，期望关闭句柄", ops)
	}
}

// 超过扫描窗口的记录体直接读取失败时也必须返回错误。
func TestScanSegmentBodyReadErrorPropagates(t *testing.T) {
	fs := newFaultFS()
	path := "/queue-scan/body.log"
	const bodyLen = 1<<20 + 1
	data := make([]byte, recordHeaderSize+bodyLen)
	binary.BigEndian.PutUint64(data[0:8], 1)
	binary.BigEndian.PutUint32(data[8:12], uint32(bodyLen))
	if err := fs.WriteFileForTest(path, data); err != nil {
		t.Fatal(err)
	}
	fs.failReadAfter(path, 1, syscall.EIO)
	fs.clearCacheLog()

	if _, _, err := scanSegment(fs, path, 1, false); !errors.Is(err, syscall.EIO) {
		t.Fatalf("err = %v，期望 EIO", err)
	}
	ops := fs.cacheLog()
	assertNoEvent(t, ops, "drop:"+path)
	if indexOfEvent(ops, "close:"+path) < 0 {
		t.Fatalf("缓存操作 = %v，期望关闭句柄", ops)
	}
}

// 恢复打开队列时，活动段读取错误必须使打开失败且保留原文件。
func TestOpenRecoveryReadErrorFailsWithoutTruncation(t *testing.T) {
	fs := newFaultFS()
	opts := testOptions()
	dir := "/queue-recover-readerror"
	s, err := openFileSpool(fs, dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	appendCacheTestRecord(t, s)
	segPath := activeSegmentPath(t, s)
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	raw := fs.RawForTest(segPath)
	fs.failNextRead(segPath, syscall.EIO)
	fs.clearCacheLog()

	if _, err := openFileSpool(fs, dir, opts); !errors.Is(err, syscall.EIO) {
		t.Fatalf("err = %v，期望 EIO", err)
	}
	if got := fs.RawForTest(segPath); !bytes.Equal(got, raw) {
		t.Fatalf("恢复读错误不应截断活动段: 原 %d 字节，现 %d 字节", len(raw), len(got))
	}
	assertNoEvent(t, fs.cacheLog(), "drop:"+segPath)
}

// v1 迁移产生的新段在滚转与收尾时释放缓存，旧日志读完后也释放缓存。
func TestMigrateLegacyDropsMigratedSegmentCaches(t *testing.T) {
	fs := newFaultFS()
	dir := "/queue-legacy-cache"
	if err := fs.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileForTest(filepath.Join(dir, keyFileName), testKey()); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, legacyQueueLog)
	if err := fs.WriteFileForTest(logPath, legacyLogFrames(t, 4)); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileForTest(filepath.Join(dir, metaFileName), v1MetaJSON(t, 0, 5)); err != nil {
		t.Fatal(err)
	}
	opts := testOptions()
	opts.SegmentBytes = 100
	s, err := openFileSpool(fs, dir, opts)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = s.Close() }()

	if !s.Stats().Migrated {
		t.Fatal("迁移后 Stats.Migrated 必须为 true")
	}
	ops := fs.cacheLog()
	for _, p := range []string{segmentPath(dir, 1), segmentPath(dir, 3)} {
		assertSyncDropClose(t, ops, p)
	}
	if indexOfEvent(ops, "drop:"+logPath) < 0 || indexOfEvent(ops, "close:"+logPath) < 0 {
		t.Fatalf("旧队列日志未在读后释放缓存: %v", ops)
	}
}

// 迁移失败时：完整扫描阶段已释放过一次源文件缓存，失败路径只关闭源文件，
// 不再第二次释放缓存。
func TestMigrateLegacyFailureDoesNotDropSourceCacheAgain(t *testing.T) {
	fs := newFaultFS()
	dir := "/queue-legacy-fail"
	if err := fs.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, legacyQueueLog)
	if err := fs.WriteFileForTest(logPath, legacyLogFrames(t, 1)); err != nil {
		t.Fatal(err)
	}
	fs.failNextWrite(segmentPath(dir, 1), 0, syscall.ENOSPC)
	fs.clearCacheLog()

	migrated, _, err := migrateLegacy(context.Background(), fs, dir, 1<<20, newTestAEAD(t))
	if err == nil || migrated {
		t.Fatalf("migrated=%v err=%v，期望写入失败", migrated, err)
	}
	ops := fs.cacheLog()
	drops := 0
	for _, op := range ops {
		if cacheEventKey(op) == cacheEventKey("drop:"+logPath) {
			drops++
		}
	}
	if drops != 1 {
		t.Fatalf("缓存操作 = %v，仅完整扫描应释放一次源文件缓存", ops)
	}
	closes := 0
	for _, op := range ops {
		if cacheEventKey(op) == cacheEventKey("close:"+logPath) {
			closes++
		}
	}
	if closes < 2 {
		t.Fatalf("缓存操作 = %v，期望扫描与失败路径都关闭源文件", ops)
	}
}

// 真实文件系统的读写句柄都必须实现缓存释放接口，且释放不影响数据完整性。
func TestRealFSHandlesImplementCacheDropper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seg.log")
	appendF, err := realFS().OpenAppend(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = appendF.Close() }()
	if _, ok := appendF.(fileCacheDropper); !ok {
		t.Fatalf("真实追加句柄 %T 未实现 fileCacheDropper", appendF)
	}
	data := bytes.Repeat([]byte("x"), 16<<10)
	if _, err := appendF.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := appendF.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := dropAppendCache(appendF); err != nil {
		t.Fatalf("dropAppendCache: %v", err)
	}

	readF, err := realFS().OpenRead(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := readF.(fileCacheDropper); !ok {
		t.Fatalf("真实只读句柄 %T 未实现 fileCacheDropper", readF)
	}
	got := make([]byte, len(data))
	if _, err := readF.ReadAt(got, 0); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("释放缓存前后文件内容不一致")
	}
	if err := closeReadDroppingCache(readF); err != nil {
		t.Fatalf("closeReadDroppingCache: %v", err)
	}
}
