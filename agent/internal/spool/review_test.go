package spool

import (
	"bytes"
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

// TestMixedCorruptionKeepsReadableRecords：单条密文损坏只退休该条，同段内
// 其余可读、未投递的记录必须仍由 ReadBatch 返回，且段文件不得被删除。
func TestMixedCorruptionKeepsReadableRecords(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFileSpoolWithOptions(dir, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	seg := singleSegmentPath(t, dir)
	scanned, _, err := scanSegment(realFS(), seg, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	target := scanned.records[9] // seq=10
	f, err := os.OpenFile(seg, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := f.ReadAt(b[:], target.Offset+recordHeaderSize); err != nil {
		f.Close()
		t.Fatal(err)
	}
	b[0] ^= 0xff
	if _, err := f.WriteAt(b[:], target.Offset+recordHeaderSize); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openTestFileSpool(t, dir)
	events, _, err := reopened.ReadBatch(0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 29 {
		t.Fatalf("可读记录必须全部返回: len=%d", len(events))
	}
	for _, ev := range events {
		if ev.Sequence == 10 {
			t.Fatal("损坏记录不得返回")
		}
	}
	if st := reopened.Stats(); st.CorruptRetired != 1 || st.Depth != 29 {
		t.Fatalf("统计错误: %+v", st)
	}
	if _, err := os.Stat(seg); err != nil {
		t.Fatalf("单条损坏不得删除整段: %v", err)
	}
}

// TestManyRetiresDoNotDeleteSegment：累计超过 maxCorruptSeqs 次 Retire 后，
// 段内可读记录仍必须可读；不得因计数上限删除整段。
func TestManyRetiresDoNotDeleteSegment(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", Options{MaxBytes: 512 << 20, SegmentBytes: 8 << 20, SyncInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seg := activeSegmentPath(t, s)
	for i := 0; i < 300; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Retire(1, "unmarshal_failed"); err != nil {
		t.Fatal(err)
	}
	for seq := uint64(1); seq <= 270; seq++ {
		if err := s.Retire(seq, "unmarshal_failed"); err != nil {
			t.Fatal(err)
		}
	}
	events, _, err := s.ReadBatch(0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 30 || events[0].Sequence != 271 {
		t.Fatalf("超过上限后行为必须不变: len=%d first=%d", len(events), events[0].Sequence)
	}
	if _, ok, _ := fs.Stat(seg); !ok {
		t.Fatal("Retire 不得删除整段")
	}
	if st := s.Stats(); st.CorruptRetired != 270 {
		t.Fatalf("CorruptRetired=%d", st.CorruptRetired)
	}
	// 后续仍可正常入队与读取。
	ev, err := s.AppendFunc(func(uint64) []byte { return []byte("next") })
	if err != nil {
		t.Fatal(err)
	}
	more, _, err := s.ReadBatch(300, 0, 0)
	if err != nil || len(more) != 1 || more[0].Sequence != ev.Sequence {
		t.Fatalf("后续入队失败: %+v err=%v", more, err)
	}
}

// TestAckRetryAfterMetaFailurePersistsBeforeDelete：meta 首次落盘失败后立即重试
// 同一 ACK 时必须先成功持久化 ACK 再删段，不得因内存游标已推进直接删段。
func TestAckRetryAfterMetaFailurePersistsBeforeDelete(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 3; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("e") }); err != nil {
			t.Fatal(err)
		}
	}
	seg := activeSegmentPath(t, s)
	fs.failNextRename(syscall.EIO)
	if err := s.Ack(3); err == nil {
		t.Fatal("meta 落盘失败必须返回 error")
	}
	if _, ok, _ := fs.Stat(seg); !ok {
		t.Fatal("meta 未落盘前不得删除段")
	}
	if m, ok, err := loadMeta(fs, "/queue"); err != nil || !ok || m.AckThrough != 0 {
		t.Fatalf("磁盘 meta 不得提前推进: ok=%v err=%v m=%+v", ok, err, m)
	}

	// 不经过周期同步，立即重试同一 through：必须先补写 meta 再删段。
	if err := s.Ack(3); err != nil {
		t.Fatalf("立即重试 ACK: %v", err)
	}
	if m, ok, err := loadMeta(fs, "/queue"); err != nil || !ok || m.AckThrough != 3 {
		t.Fatalf("重试 ACK 未先持久化成功: ok=%v err=%v m=%+v", ok, err, m)
	}
	if _, ok, _ := fs.Stat(seg); ok {
		t.Fatal("重试 ACK 持久化成功后应删除已覆盖段")
	}

	// 模拟崩溃重开：已送达事件不得重投，也不得误报 LostTail。
	crashSpool(t, s)
	reopened, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if events, _, err := reopened.ReadBatch(0, 0, 0); err != nil || len(events) != 0 {
		t.Fatalf("已确认事件不得重投: len=%d err=%v", len(events), err)
	}
	if st := reopened.Stats(); st.LostTail != 0 {
		t.Fatalf("不得误报 LostTail: %+v", st)
	}
}

// TestSyncEachRollbackRollsSegmentSoRestartRecoversLaterRecords：SyncEach fsync
// 失败回滚后必须滚段；若继续写同一段会留下段内序号空洞，重启扫描会在空洞处
// 截断并丢失后续成功记录。
func TestSyncEachRollbackRollsSegmentSoRestartRecoversLaterRecords(t *testing.T) {
	t.Run("non-empty segment", func(t *testing.T) {
		fs := newFaultFS()
		opts := testOptions()
		opts.SyncMode = SyncEach
		s, err := openFileSpool(fs, "/queue", opts)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("first") }); err != nil {
			t.Fatal(err)
		}
		seg := activeSegmentPath(t, s)
		fs.failNextSync(seg, syscall.EIO)
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("lost") }); !errors.Is(err, syscall.EIO) {
			t.Fatalf("应返回 fsync 错误，实际 %v", err)
		}
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("third") }); err != nil {
			t.Fatalf("恢复写入失败: %v", err)
		}
		if next := activeSegmentPath(t, s); next == seg {
			t.Fatal("回滚后活动段必须滚动到新段")
		}
		if st := s.Stats(); st.WriteFailed != 1 {
			t.Fatalf("WriteFailed 错误: %+v", st)
		}
		crashSpool(t, s)

		reopened, err := openFileSpool(fs, "/queue", opts)
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		events, _, err := reopened.ReadBatch(0, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) != 2 || events[0].Sequence != 1 || events[1].Sequence != 3 {
			t.Fatalf("重启后应恢复 seq1 与 seq3: %+v", events)
		}
		if !bytes.Equal(events[0].Data, []byte("first")) || !bytes.Equal(events[1].Data, []byte("third")) {
			t.Fatalf("恢复内容错误: %+v", events)
		}
		if st := reopened.Stats(); st.WriteFailed != 1 || st.LostTail != 0 {
			t.Fatalf("重启统计错误: %+v", st)
		}
	})

	t.Run("empty segment", func(t *testing.T) {
		fs := newFaultFS()
		opts := testOptions()
		opts.SyncMode = SyncEach
		s, err := openFileSpool(fs, "/queue", opts)
		if err != nil {
			t.Fatal(err)
		}
		seg := activeSegmentPath(t, s)
		fs.failNextSync(seg, syscall.EIO)
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("lost") }); !errors.Is(err, syscall.EIO) {
			t.Fatalf("应返回 fsync 错误，实际 %v", err)
		}
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("second") }); err != nil {
			t.Fatalf("恢复写入失败: %v", err)
		}
		crashSpool(t, s)

		reopened, err := openFileSpool(fs, "/queue", opts)
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		events, _, err := reopened.ReadBatch(0, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) != 1 || events[0].Sequence != 2 || !bytes.Equal(events[0].Data, []byte("second")) {
			t.Fatalf("重启后应恢复 seq2: %+v", events)
		}
	})
}

// TestAckRetriesUnlinkOnNextCall：unlink 失败后相同 ACK 的重试与后续 Append
// 都必须重试删除，且不得把已覆盖段误计为容量淘汰。
func TestAckRetriesUnlinkOnNextCall(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 5; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("e") }); err != nil {
			t.Fatal(err)
		}
	}
	seg := activeSegmentPath(t, s)
	fs.failNextRemove(seg, syscall.EACCES)
	if err := s.Ack(5); err == nil {
		t.Fatal("unlink 失败必须返回 error")
	}
	if _, ok, _ := fs.Stat(seg); !ok {
		t.Fatal("unlink 失败后段必须保留")
	}
	if st := s.Stats(); st.LastAcked != 5 || st.CapacityDropped != 0 {
		t.Fatalf("游标/淘汰计数错误: %+v", st)
	}
	// 相同 ACK 重试删除。
	if err := s.Ack(5); err != nil {
		t.Fatalf("重试删除: %v", err)
	}
	if _, ok, _ := fs.Stat(seg); ok {
		t.Fatal("重试后已覆盖段应被删除")
	}
	if st := s.Stats(); st.CapacityDropped != 0 {
		t.Fatalf("unlink 失败不得计入容量淘汰: %+v", st)
	}
}

// TestRetirePersistsAndReopenDoesNotDoubleCount：Retire 立即落盘，重启后仍跳过
// 该序号且损坏计数不重复累加。
func TestRetirePersistsAndReopenDoesNotDoubleCount(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFileSpoolWithOptions(dir, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("e") }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Retire(2, "unmarshal_failed"); err != nil {
		t.Fatal(err)
	}
	m, ok, err := loadMeta(realFS(), dir)
	if err != nil || !ok {
		t.Fatalf("meta: ok=%v err=%v", ok, err)
	}
	if m.CorruptRetired != 1 || len(m.CorruptSeqs) != 1 || m.CorruptSeqs[0] != 2 {
		t.Fatalf("Retire 未立即持久化: %+v", m)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestFileSpool(t, dir)
	events, _, err := reopened.ReadBatch(0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Sequence != 1 || events[1].Sequence != 3 {
		t.Fatalf("重启后必须继续跳过 seq2: %+v", events)
	}
	if got := reopened.Stats().CorruptRetired; got != 1 {
		t.Fatalf("重启后 CorruptRetired=%d，不得重复累加", got)
	}
}

// TestAckPersistsBeforeDeletingSegments：meta 落盘失败时不得删除段；模拟崩溃
// 后恢复不得把已送达事件误报为 LostTail。
func TestAckPersistsBeforeDeletingSegments(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("e") }); err != nil {
			t.Fatal(err)
		}
	}
	seg := activeSegmentPath(t, s)
	fs.failNextRename(syscall.EIO)
	if err := s.Ack(5); err == nil {
		t.Fatal("meta 落盘失败必须返回 error")
	}
	if _, ok, _ := fs.Stat(seg); !ok {
		t.Fatal("ACK 未落盘前不得删除段")
	}
	m, ok, err := loadMeta(fs, "/queue")
	if err != nil || !ok || m.AckThrough != 0 {
		t.Fatalf("磁盘 meta 不得提前推进: ok=%v err=%v m=%+v", ok, err, m)
	}
	crashSpool(t, s)

	reopened, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	events, _, err := reopened.ReadBatch(0, 0, 0)
	if err != nil || len(events) != 5 {
		t.Fatalf("恢复后应重新投递: len=%d err=%v", len(events), err)
	}
	if st := reopened.Stats(); st.LostTail != 0 {
		t.Fatalf("不得把未删段误报为 LostTail: %+v", st)
	}
}

func TestAppendRejectsOversizePayload(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	payload := bytes.Repeat([]byte("x"), maxAppendPayload+1)
	if _, err := s.AppendFunc(func(uint64) []byte { return payload }); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("超限事件必须被拒绝: %v", err)
	}
	st := s.Stats()
	if st.WriteFailed != 1 || st.NextSequence != 2 || st.Depth != 0 {
		t.Fatalf("统计错误: %+v", st)
	}
	if _, err := s.AppendFunc(func(uint64) []byte { return bytes.Repeat([]byte("y"), 1024) }); err != nil {
		t.Fatalf("正常事件仍可入队: %v", err)
	}
}

// crashSpool 模拟进程崩溃：停止后台任务、关闭活动段句柄并释放锁，但不写 meta。
func crashSpool(t *testing.T, s *FileSpool) {
	t.Helper()
	s.closeOnce.Do(func() { close(s.stopCh) })
	s.wg.Wait()
	s.mu.Lock()
	if s.active != nil {
		_ = s.active.close()
		s.active = nil
	}
	s.closed = true
	release := s.release
	s.release = nil
	s.mu.Unlock()
	if release != nil {
		if err := release(); err != nil {
			t.Fatalf("释放锁: %v", err)
		}
	}
}
