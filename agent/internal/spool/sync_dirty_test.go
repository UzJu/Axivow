package spool

import (
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// syncCountingFS 包装 faultFS，记录活动段/临时文件的 Sync、meta Rename 与
// 目录 Sync 次数，并保留故障注入能力。
type syncCountingFS struct {
	*faultFS
	queueDir string

	cntMu       sync.Mutex
	syncs       map[string]int
	dirSyncs    int
	metaRenames int
}

func newSyncCountingFS(dir string) *syncCountingFS {
	return &syncCountingFS{
		faultFS:  newFaultFS(),
		queueDir: dir,
		syncs:    map[string]int{},
	}
}

func (c *syncCountingFS) recordSync(path string) {
	c.cntMu.Lock()
	defer c.cntMu.Unlock()
	if c.syncs == nil {
		c.syncs = map[string]int{}
	}
	c.syncs[filepath.Clean(path)]++
}

func (c *syncCountingFS) resetCounts() {
	c.cntMu.Lock()
	defer c.cntMu.Unlock()
	c.syncs = map[string]int{}
	c.dirSyncs = 0
	c.metaRenames = 0
}

func (c *syncCountingFS) syncCount(path string) int {
	c.cntMu.Lock()
	defer c.cntMu.Unlock()
	return c.syncs[filepath.Clean(path)]
}

func (c *syncCountingFS) totalSyncs() int {
	c.cntMu.Lock()
	defer c.cntMu.Unlock()
	total := 0
	for _, n := range c.syncs {
		total += n
	}
	return total
}

func (c *syncCountingFS) metaRenameCount() int {
	c.cntMu.Lock()
	defer c.cntMu.Unlock()
	return c.metaRenames
}

func (c *syncCountingFS) dirSyncCount() int {
	c.cntMu.Lock()
	defer c.cntMu.Unlock()
	return c.dirSyncs
}

func (c *syncCountingFS) OpenAppend(path string) (appendFile, error) {
	f, err := c.faultFS.OpenAppend(path)
	if err != nil {
		return nil, err
	}
	return &countingAppend{appendFile: f, path: filepath.Clean(path), fs: c}, nil
}

func (c *syncCountingFS) CreateTemp(dir, pattern string) (tempFile, error) {
	f, err := c.faultFS.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	return &countingTemp{tempFile: f, path: filepath.Clean(f.Name()), fs: c}, nil
}

func (c *syncCountingFS) Rename(oldPath, newPath string) error {
	err := c.faultFS.Rename(oldPath, newPath)
	if filepath.Clean(newPath) == filepath.Clean(metaPath(c.queueDir)) {
		c.cntMu.Lock()
		c.metaRenames++
		c.cntMu.Unlock()
	}
	return err
}

func (c *syncCountingFS) SyncDir(path string) error {
	c.cntMu.Lock()
	c.dirSyncs++
	c.cntMu.Unlock()
	return c.faultFS.SyncDir(path)
}

type countingAppend struct {
	appendFile
	path string
	fs   *syncCountingFS
}

func (a *countingAppend) Sync() error {
	a.fs.recordSync(a.path)
	return a.appendFile.Sync()
}

type countingTemp struct {
	tempFile
	path string
	fs   *syncCountingFS
}

func (t *countingTemp) Sync() error {
	t.fs.recordSync(t.path)
	return t.tempFile.Sync()
}

func trackingOptions() Options {
	return Options{
		MaxBytes:     512 << 20,
		SegmentBytes: 1 << 20,
		SyncInterval: 200 * time.Millisecond,
	}
}

func openTrackingSpool(t *testing.T, fs *syncCountingFS, opts Options) *FileSpool {
	t.Helper()
	s, err := openFileSpool(fs, fs.queueDir, opts)
	if err != nil {
		t.Fatalf("openFileSpool: %v", err)
	}
	return s
}

// 空队列在多个 syncInterval（虚拟 60 秒）内不得周期重写 meta 或同步活动段；
// 启动仍写 unclean 标记，Close 仍刷写活动段并写 Clean=true。
func TestIdleQueueSkipsPeriodicSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const dir = "/queue-idle"
		fs := newSyncCountingFS(dir)
		s := openTrackingSpool(t, fs, trackingOptions())
		synctest.Wait()

		m, ok, err := loadMeta(fs, dir)
		if err != nil || !ok {
			t.Fatalf("启动 meta 缺失: ok=%v err=%v", ok, err)
		}
		if m.Clean {
			t.Fatal("启动必须写入 Clean=false 标记")
		}

		fs.resetCounts()
		time.Sleep(60 * time.Second)
		synctest.Wait()

		if got := fs.metaRenameCount(); got != 0 {
			t.Fatalf("空队列空闲 60s 内 meta 重写次数 = %d，期望 0", got)
		}
		if got := fs.totalSyncs(); got != 0 {
			t.Fatalf("空队列空闲 60s 内文件同步次数 = %d，期望 0", got)
		}
		if got := fs.dirSyncCount(); got != 0 {
			t.Fatalf("空队列空闲 60s 内目录同步次数 = %d，期望 0", got)
		}

		seg := activeSegmentPath(t, s)
		fs.resetCounts()
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if got := fs.syncCount(seg); got != 1 {
			t.Fatalf("Close 活动段同步次数 = %d，期望 1", got)
		}
		if got := fs.metaRenameCount(); got != 1 {
			t.Fatalf("Close meta 写入次数 = %d，期望 1", got)
		}
		m, ok, err = loadMeta(fs, dir)
		if err != nil || !ok || !m.Clean {
			t.Fatalf("Close 后 meta 应为 Clean=true: ok=%v err=%v m=%+v", ok, err, m)
		}
	})
}

// Append 后在下一个周期同步一次并清除 dirty；之后空闲不再重复同步。
func TestAppendSyncsOnceThenClearsDirty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const dir = "/queue-append"
		fs := newSyncCountingFS(dir)
		opts := trackingOptions()
		s := openTrackingSpool(t, fs, opts)
		synctest.Wait()
		fs.resetCounts()

		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatalf("AppendFunc: %v", err)
		}
		seg := activeSegmentPath(t, s)
		if fs.totalSyncs() != 0 || fs.metaRenameCount() != 0 {
			t.Fatal("SyncBatched 下 Append 不应立即同步")
		}

		time.Sleep(opts.SyncInterval)
		synctest.Wait()
		if got := fs.syncCount(seg); got != 1 {
			t.Fatalf("Append 后活动段同步次数 = %d，期望 1", got)
		}
		if got := fs.metaRenameCount(); got != 1 {
			t.Fatalf("Append 后 meta 写入次数 = %d，期望 1", got)
		}
		m, ok, err := loadMeta(fs, dir)
		if err != nil || !ok || m.NextSequence != 2 {
			t.Fatalf("周期同步后 meta NextSequence 错误: ok=%v err=%v m=%+v", ok, err, m)
		}

		fs.resetCounts()
		time.Sleep(5 * opts.SyncInterval)
		synctest.Wait()
		if fs.totalSyncs() != 0 || fs.metaRenameCount() != 0 || fs.dirSyncCount() != 0 {
			t.Fatalf("dirty 清零后空闲仍有同步: sync=%d rename=%d dir=%d",
				fs.totalSyncs(), fs.metaRenameCount(), fs.dirSyncCount())
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

// 活动段 fsync 失败时保留 dirty，下个周期重试并在成功后清除。
func TestPeriodicSegmentSyncFailureRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const dir = "/queue-seg-fail"
		fs := newSyncCountingFS(dir)
		opts := trackingOptions()
		s := openTrackingSpool(t, fs, opts)
		synctest.Wait()
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatalf("AppendFunc: %v", err)
		}
		seg := activeSegmentPath(t, s)
		fs.failNextSync(seg, syscall.EIO)
		fs.resetCounts()

		time.Sleep(opts.SyncInterval)
		synctest.Wait()
		if got := fs.syncCount(seg); got != 1 {
			t.Fatalf("首轮活动段同步尝试 = %d，期望 1", got)
		}
		if got := fs.metaRenameCount(); got != 1 {
			t.Fatalf("meta 应在独立成功路径落盘: rename=%d", got)
		}

		time.Sleep(opts.SyncInterval)
		synctest.Wait()
		if got := fs.syncCount(seg); got != 2 {
			t.Fatalf("失败后下一周期应重试活动段同步: sync=%d", got)
		}
		if got := fs.metaRenameCount(); got != 1 {
			t.Fatalf("meta 已落盘不应重复写: rename=%d", got)
		}

		fs.resetCounts()
		time.Sleep(3 * opts.SyncInterval)
		synctest.Wait()
		if fs.totalSyncs() != 0 || fs.metaRenameCount() != 0 {
			t.Fatalf("重试成功后空闲仍有同步: sync=%d rename=%d", fs.totalSyncs(), fs.metaRenameCount())
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

// meta 原子写失败时保留 dirty，下个周期重试且仅重试 meta，不重复同步活动段。
func TestPeriodicMetaSyncFailureRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const dir = "/queue-meta-fail"
		fs := newSyncCountingFS(dir)
		opts := trackingOptions()
		s := openTrackingSpool(t, fs, opts)
		synctest.Wait()
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatalf("AppendFunc: %v", err)
		}
		seg := activeSegmentPath(t, s)
		fs.failNextRename(syscall.EIO)
		fs.resetCounts()

		time.Sleep(opts.SyncInterval)
		synctest.Wait()
		if got := fs.syncCount(seg); got != 1 {
			t.Fatalf("首轮活动段同步尝试 = %d，期望 1", got)
		}
		if got := fs.metaRenameCount(); got != 1 {
			t.Fatalf("meta 重命名尝试 = %d，期望 1", got)
		}
		if m, ok, err := loadMeta(fs, dir); err != nil || !ok || m.NextSequence != 1 {
			t.Fatalf("失败轮不应推进磁盘 meta: ok=%v err=%v m=%+v", ok, err, m)
		}

		time.Sleep(opts.SyncInterval)
		synctest.Wait()
		if got := fs.syncCount(seg); got != 1 {
			t.Fatalf("仅 meta 失败时不应重复同步活动段: sync=%d", got)
		}
		if got := fs.metaRenameCount(); got != 2 {
			t.Fatalf("meta 应在下一周期重试: rename=%d", got)
		}
		if m, ok, err := loadMeta(fs, dir); err != nil || !ok || m.NextSequence != 2 {
			t.Fatalf("重试成功后 meta 未落盘: ok=%v err=%v m=%+v", ok, err, m)
		}

		fs.resetCounts()
		time.Sleep(3 * opts.SyncInterval)
		synctest.Wait()
		if fs.totalSyncs() != 0 || fs.metaRenameCount() != 0 || fs.dirSyncCount() != 0 {
			t.Fatalf("重试成功后空闲仍有同步: sync=%d rename=%d dir=%d",
				fs.totalSyncs(), fs.metaRenameCount(), fs.dirSyncCount())
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

// 显式 Sync 必须立即刷写活动段与 meta，并清除 dirty；之后空闲不再重复同步。
func TestExplicitSyncFlushesAndClearsDirty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const dir = "/queue-explicit-sync"
		fs := newSyncCountingFS(dir)
		opts := trackingOptions()
		opts.SyncInterval = time.Hour
		s := openTrackingSpool(t, fs, opts)
		synctest.Wait()
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatalf("AppendFunc: %v", err)
		}
		seg := activeSegmentPath(t, s)
		fs.resetCounts()

		if err := s.Sync(); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		if got := fs.syncCount(seg); got != 1 {
			t.Fatalf("显式 Sync 活动段同步次数 = %d，期望 1", got)
		}
		if got := fs.metaRenameCount(); got != 1 {
			t.Fatalf("显式 Sync meta 写入次数 = %d，期望 1", got)
		}
		if m, ok, err := loadMeta(fs, dir); err != nil || !ok || m.NextSequence != 2 {
			t.Fatalf("显式 Sync 后 meta 未落盘: ok=%v err=%v m=%+v", ok, err, m)
		}

		fs.resetCounts()
		time.Sleep(2 * opts.SyncInterval)
		synctest.Wait()
		if fs.totalSyncs() != 0 || fs.metaRenameCount() != 0 {
			t.Fatalf("显式 Sync 后空闲仍有同步: sync=%d rename=%d", fs.totalSyncs(), fs.metaRenameCount())
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

// ACK 推进 meta 失败时保留 dirty 且不删段；周期同步重试 meta 成功后，重复
// ACK 清理已覆盖段。已有持久化游标时即使无新事件也不会重复写 meta。
func TestAckPersistsBeforeDeleteAndRetriesDirtyMeta(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const dir = "/queue-ack"
		fs := newSyncCountingFS(dir)
		opts := trackingOptions()
		s := openTrackingSpool(t, fs, opts)
		synctest.Wait()
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatalf("AppendFunc: %v", err)
		}
		seg := activeSegmentPath(t, s)

		fs.failNextRename(syscall.EIO)
		if err := s.Ack(1); err == nil {
			t.Fatal("ACK meta 落盘失败必须返回 error")
		}
		if _, ok, _ := fs.Stat(seg); !ok {
			t.Fatal("ACK meta 未落盘前不得删除段")
		}
		if m, ok, err := loadMeta(fs, dir); err != nil || !ok || m.AckThrough != 0 {
			t.Fatalf("磁盘 meta 不得提前推进: ok=%v err=%v m=%+v", ok, err, m)
		}

		// 周期同步应重试失败的 meta 写入，并持久化 ACK 游标。
		time.Sleep(opts.SyncInterval)
		synctest.Wait()
		if m, ok, err := loadMeta(fs, dir); err != nil || !ok || m.AckThrough != 1 {
			t.Fatalf("周期同步未重试 ACK meta: ok=%v err=%v m=%+v", ok, err, m)
		}
		if _, ok, _ := fs.Stat(seg); !ok {
			t.Fatal("周期同步只写 meta，不应删除段")
		}

		// 相同 ACK 重试删除：已持久化的游标无需再次写 meta。
		fs.resetCounts()
		if err := s.Ack(1); err != nil {
			t.Fatalf("重试 ACK: %v", err)
		}
		if _, ok, _ := fs.Stat(seg); ok {
			t.Fatal("重试 ACK 后已覆盖段应被删除")
		}
		if got := fs.metaRenameCount(); got != 0 {
			t.Fatalf("游标未变化时 ACK 不应重写 meta: rename=%d", got)
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}
