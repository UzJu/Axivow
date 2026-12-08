package spool

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAppendOnENOSPCReturnsErrorAndKeepsOffsetsAligned(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seg := activeSegmentPath(t, s)
	fs.failNextWrite(seg, 7, syscall.ENOSPC)

	payload := bytes.Repeat([]byte("x"), 64)
	if _, err := s.AppendFunc(func(uint64) []byte { return payload }); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("应返回 ENOSPC，实际 %v", err)
	}
	st := s.Stats()
	if st.WriteFailed != 1 || st.NextSequence != 2 {
		t.Fatalf("统计错误: %+v", st)
	}
	// 写失败后要么空段被移除，要么回滚为 0 字节；不得留下部分记录。
	if size, ok, _ := fs.Stat(seg); ok && size != 0 {
		t.Fatalf("部分写入未回滚/清理: size=%d", size)
	}

	if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
		t.Fatalf("恢复写失败: %v", err)
	}
	pending, err := s.Pending(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Sequence != 2 || !bytes.Equal(pending[0].Data, payload) {
		t.Fatalf("offset 错位: %+v", pending)
	}
}

func TestAppendRejectsNilPayloadAndCountsFailure(t *testing.T) {
	s := openTestFileSpool(t, t.TempDir())
	if _, err := s.AppendFunc(func(uint64) []byte { return nil }); !errors.Is(err, ErrRecordEmpty) {
		t.Fatalf("nil payload 应报错: %v", err)
	}
	st := s.Stats()
	if st.WriteFailed != 1 || st.NextSequence != 2 || st.Depth != 0 {
		t.Fatalf("统计错误: %+v", st)
	}
}

// TestSyncEachFailureIsCountedAndRolledBack 断言 SyncEach 下 fsync 失败不能被
// 当成已入队：记录必须回退、计入 WriteFailed，且不进入 Pending。
func TestSyncEachFailureIsCountedAndRolledBack(t *testing.T) {
	fs := newFaultFS()
	opts := testOptions()
	opts.SyncMode = SyncEach
	s, err := openFileSpool(fs, "/queue", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seg := activeSegmentPath(t, s)
	fs.failNextSync(seg, syscall.EIO)

	if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); !errors.Is(err, syscall.EIO) {
		t.Fatalf("应返回 fsync 错误，实际 %v", err)
	}
	st := s.Stats()
	if st.WriteFailed != 1 {
		t.Fatalf("SyncEach 失败必须计入 WriteFailed: %+v", st)
	}
	if st.Depth != 0 {
		t.Fatalf("fsync 失败记录不得留在 Pending: depth=%d", st.Depth)
	}
	if pending, _ := s.Pending(0, 0); len(pending) != 0 {
		t.Fatalf("fsync 失败记录仍可读: %+v", pending)
	}
	if size, ok, _ := fs.Stat(seg); !ok || size != 0 {
		t.Fatalf("失败记录未回退: size=%d", size)
	}
	// 后续写入恢复正常，序号不重复。
	ev, err := s.AppendFunc(func(uint64) []byte { return []byte("next") })
	if err != nil {
		t.Fatalf("恢复写失败: %v", err)
	}
	if ev.Sequence != 2 {
		t.Fatalf("序号应为 2，实际 %d", ev.Sequence)
	}
	if pending, _ := s.Pending(0, 0); len(pending) != 1 || pending[0].Sequence != 2 {
		t.Fatalf("恢复后 Pending 错误: %+v", pending)
	}
}

func TestAckBeyondNextSequenceIsIgnored(t *testing.T) {
	s := openTestFileSpool(t, t.TempDir())
	for i := 0; i < 3; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("e") }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Ack(100); !errors.Is(err, ErrAckOutOfRange) {
		t.Fatalf("err=%v", err)
	}
	if s.LastAcked() != 0 || s.Stats().AckRejected != 1 {
		t.Fatalf("越界 ACK 不得推进游标: last=%d st=%+v", s.LastAcked(), s.Stats())
	}
	// 后续事件仍可发送。
	if _, err := s.AppendFunc(func(uint64) []byte { return []byte("f") }); err != nil {
		t.Fatal(err)
	}
	pending, err := s.Pending(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 4 || pending[3].Sequence != 4 {
		t.Fatalf("越界 ACK 卡死后续事件: %+v", pending)
	}
}

func TestAckDeletesSegmentsAndKeepsPartialSegment(t *testing.T) {
	s := openTestFileSpoolWith(t, t.TempDir(), Options{MaxBytes: 4 << 20, SegmentBytes: 8 << 10})
	const n = 40
	for i := 0; i < n; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return bytes.Repeat([]byte("a"), 512) }); err != nil {
			t.Fatal(err)
		}
	}
	before := func() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.segs) }()
	if before < 2 {
		t.Fatalf("应滚出多个段，实际 %d", before)
	}
	if err := s.Ack(10); err != nil {
		t.Fatal(err)
	}
	if s.LastAcked() != 10 || s.Depth() != n-10 {
		t.Fatalf("last=%d depth=%d", s.LastAcked(), s.Depth())
	}
	// 逐条 ACK 不得改写数据段；只允许删除整段。
	if err := s.Ack(11); err != nil {
		t.Fatal(err)
	}
	if s.Depth() != n-11 {
		t.Fatalf("depth=%d", s.Depth())
	}
}

func TestCapacityEvictionKeepsAckHonestAndCountsDropped(t *testing.T) {
	s := openTestFileSpoolWith(t, t.TempDir(), Options{MaxBytes: 128 << 10, SegmentBytes: 32 << 10})
	const n = 400
	for i := 0; i < n; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return bytes.Repeat([]byte("z"), 1024) }); err != nil {
			t.Fatal(err)
		}
	}
	st := s.Stats()
	if st.CapacityDropped == 0 {
		t.Fatal("应发生容量淘汰")
	}
	if st.LastAcked != 0 {
		t.Fatalf("淘汰不得写入 LastAcked: %d", st.LastAcked)
	}
	if st.Bytes > 128<<10 {
		t.Fatalf("容量越界: %d", st.Bytes)
	}
	pending, err := s.Pending(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) == 0 || pending[0].Sequence != st.OldestSequence {
		t.Fatalf("Pending 起点错误: oldest=%d first=%d", st.OldestSequence, pending[0].Sequence)
	}
}

func TestOpenRebuildsWhenMetaCorrupted(t *testing.T) {
	dir := t.TempDir()
	s := openTestFileSpool(t, dir)
	for i := 0; i < 3; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, metaFileName), []byte("\x00\x00\x00\x00{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened := openTestFileSpool(t, dir)
	if reopened.Depth() != 3 {
		t.Fatalf("meta 损坏后必须按段重建: depth=%d", reopened.Depth())
	}
	if stopped := reopened.Stats(); stopped.LastAcked != 0 || !stopped.Unclean {
		t.Fatalf("损坏 meta 必须视为非正常关闭: %+v", stopped)
	}
}

func TestCloseWritesCleanFlagAndReopenKeepsRecords(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFileSpoolWithOptions(dir, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestFileSpool(t, dir)
	if reopened.Depth() != 5 {
		t.Fatalf("重开后 Depth=%d", reopened.Depth())
	}
	if reopened.Stats().Unclean {
		t.Fatal("正常关闭不得标记 Unclean")
	}
	pending, err := reopened.Pending(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, ev := range pending {
		if ev.Sequence != uint64(i+1) || string(ev.Data) != "payload" {
			t.Fatalf("第 %d 条错位: %+v", i, ev)
		}
	}
}

func TestAccountingInvariant(t *testing.T) {
	t.Run("clean", func(t *testing.T) {
		s := openTestFileSpool(t, t.TempDir())
		const n = 10
		for i := 0; i < n; i++ {
			if _, err := s.AppendFunc(func(uint64) []byte { return []byte("e") }); err != nil {
				t.Fatal(err)
			}
		}
		events, _, err := s.ReadBatch(0, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		st := s.Stats()
		allocated := st.NextSequence - 1
		if allocated != uint64(len(events))+st.CapacityDropped+st.CorruptRetired+st.LostTail+st.WriteFailed {
			t.Fatalf("不变量失败: allocated=%d events=%d stats=%+v", allocated, len(events), st)
		}
	})
	t.Run("write-failed", func(t *testing.T) {
		fs := newFaultFS()
		s, err := openFileSpool(fs, "/queue", testOptions())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		fs.failNextWrite(activeSegmentPath(t, s), 3, syscall.ENOSPC)
		const n = 5
		for i := 0; i < n; i++ {
			_, _ = s.AppendFunc(func(uint64) []byte { return []byte("e") })
		}
		events, _, err := s.ReadBatch(0, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		st := s.Stats()
		allocated := st.NextSequence - 1
		if allocated != uint64(len(events))+st.CapacityDropped+st.CorruptRetired+st.LostTail+st.WriteFailed {
			t.Fatalf("不变量失败: allocated=%d events=%d stats=%+v", allocated, len(events), st)
		}
		if st.WriteFailed != 1 {
			t.Fatalf("WriteFailed=%d", st.WriteFailed)
		}
	})
	t.Run("capacity", func(t *testing.T) {
		s := openTestFileSpoolWith(t, t.TempDir(), Options{MaxBytes: 128 << 10, SegmentBytes: 32 << 10})
		const n = 400
		for i := 0; i < n; i++ {
			if _, err := s.AppendFunc(func(uint64) []byte { return bytes.Repeat([]byte("z"), 1024) }); err != nil {
				t.Fatal(err)
			}
		}
		events, _, err := s.ReadBatch(0, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		st := s.Stats()
		allocated := st.NextSequence - 1
		if allocated != uint64(len(events))+st.CapacityDropped+st.CorruptRetired+st.LostTail+st.WriteFailed {
			t.Fatalf("不变量失败: allocated=%d events=%d stats=%+v", allocated, len(events), st)
		}
	})
}

func TestQueueLockRejectsSecondOpen(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFileSpoolWithOptions(dir, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := OpenFileSpoolWithOptions(dir, testOptions()); !errors.Is(err, ErrQueueLocked) {
		t.Fatalf("第二个实例必须被拒绝: %v", err)
	}
}
