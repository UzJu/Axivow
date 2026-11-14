package spool

import (
	"bytes"
	"os"
	"testing"
)

func TestReadBatchRespectsByteBudget(t *testing.T) {
	s := openTestFileSpool(t, t.TempDir())
	const n = 100
	for i := 0; i < n; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return bytes.Repeat([]byte("r"), 1024) }); err != nil {
			t.Fatal(err)
		}
	}
	events, next, err := s.ReadBatch(0, 500, 10<<10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 10 {
		t.Fatalf("len=%d，期望 10 条（10KiB 预算）", len(events))
	}
	for i, ev := range events {
		if ev.Sequence != uint64(i+1) || len(ev.Data) != 1024 {
			t.Fatalf("第 %d 条异常: seq=%d len=%d", i, ev.Sequence, len(ev.Data))
		}
	}
	if next != events[len(events)-1].Sequence {
		t.Fatalf("nextAfter=%d，期望 %d", next, events[len(events)-1].Sequence)
	}
	more, _, err := s.ReadBatch(next, 500, 10<<10)
	if err != nil {
		t.Fatal(err)
	}
	if len(more) != 10 || more[0].Sequence != next+1 {
		t.Fatalf("续读错误: len=%d first=%d", len(more), more[0].Sequence)
	}
}

func TestReadBatchReturnsSingleEventLargerThanBudget(t *testing.T) {
	s := openTestFileSpool(t, t.TempDir())
	if _, err := s.AppendFunc(func(uint64) []byte { return bytes.Repeat([]byte("b"), 64<<10) }); err != nil {
		t.Fatal(err)
	}
	events, next, err := s.ReadBatch(0, 500, 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || len(events[0].Data) != 64<<10 || next != events[0].Sequence {
		t.Fatalf("超预算大事件必须单独返回: len=%d next=%d", len(events), next)
	}
}

func TestReadBatchNoByteLimitAndEmptyQueue(t *testing.T) {
	s := openTestFileSpool(t, t.TempDir())
	events, next, err := s.ReadBatch(0, 500, 0)
	if err != nil || len(events) != 0 || next != 0 {
		t.Fatalf("空队列: events=%v next=%d err=%v", events, next, err)
	}
	for i := 0; i < 5; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("e") }); err != nil {
			t.Fatal(err)
		}
	}
	events, next, err = s.ReadBatch(0, 0, 0) // maxCount<=0 且不限字节
	if err != nil || len(events) != 5 || next != 5 {
		t.Fatalf("不限预算: len=%d next=%d err=%v", len(events), next, err)
	}
}

func TestReadBatchRetiresCorruptRecordAndContinues(t *testing.T) {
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
	// 翻转 seq=2 记录的密文首字节：帧结构完好，仅 AEAD 校验失败。
	seg := singleSegmentPath(t, dir)
	scanned, _, err := scanSegment(realFS(), seg, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	target := scanned.records[1]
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
	events, next, err := reopened.ReadBatch(0, 500, 0)
	if err != nil {
		t.Fatalf("损坏记录不得返回硬错误: %v", err)
	}
	if len(events) != 2 || events[0].Sequence != 1 || events[1].Sequence != 3 {
		t.Fatalf("应跳过 seq2: %+v", events)
	}
	if next != 3 || reopened.Stats().CorruptRetired != 1 {
		t.Fatalf("next=%d stats=%+v", next, reopened.Stats())
	}
	if _, _, err := reopened.ReadBatch(0, 500, 0); err != nil {
		t.Fatal(err)
	}
	if got := reopened.Stats().CorruptRetired; got != 1 {
		t.Fatalf("退休必须幂等，CorruptRetired=%d", got)
	}
}

func TestReadBatchSkipsTamperedHeader(t *testing.T) {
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
	seg := singleSegmentPath(t, dir)
	scanned, _, err := scanSegment(realFS(), seg, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	// 翻转 seq=2 记录帧头的最高字节：帧结构完好，但 seq 不再等于期望值。
	f, err := os.OpenFile(seg, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	off := scanned.records[1].Offset
	if _, err := f.ReadAt(b[:], off); err != nil {
		f.Close()
		t.Fatal(err)
	}
	b[0] ^= 0xff
	if _, err := f.WriteAt(b[:], off); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openTestFileSpool(t, dir)
	events, _, err := reopened.ReadBatch(0, 500, 0)
	if err != nil {
		t.Fatalf("篡改头不得 panic: %v", err)
	}
	if len(events) != 1 || events[0].Sequence != 1 {
		t.Fatalf("损坏点之前的记录必须保留: %+v", events)
	}
	st := reopened.Stats()
	// 伪造 seq 不得抬高 nextSeq。
	if st.NextSequence != 4 {
		t.Fatalf("nextSeq 被伪造值抬高: %d", st.NextSequence)
	}
	// seq2/seq3 被截断，但必须计入 LostTail，不能静默销毁。
	if st.LostTail != 2 {
		t.Fatalf("LostTail=%d，期望 2（seq2/seq3）", st.LostTail)
	}
	allocated := st.NextSequence - 1
	if allocated != uint64(len(events))+st.CapacityDropped+st.CorruptRetired+st.LostTail+st.WriteFailed {
		t.Fatalf("账目不守恒: allocated=%d events=%d stats=%+v", allocated, len(events), st)
	}
}

func TestReadBatchDoesNotStatPerRecord(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 50; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("s") }); err != nil {
			t.Fatal(err)
		}
	}
	before := fs.statCalls()
	if _, _, err := s.ReadBatch(0, 500, 0); err != nil {
		t.Fatal(err)
	}
	if got := fs.statCalls() - before; got > 2 {
		t.Fatalf("ReadBatch 触发了 %d 次 Stat，必须按段而不是按记录", got)
	}
}

func TestReadBatchRetireIdempotent(t *testing.T) {
	s := openTestFileSpool(t, t.TempDir())
	for i := 0; i < 3; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("e") }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Retire(2, "unmarshal_failed"); err != nil {
		t.Fatal(err)
	}
	if err := s.Retire(2, "unmarshal_failed"); err != nil {
		t.Fatal(err)
	}
	events, _, err := s.ReadBatch(0, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[1].Sequence != 3 {
		t.Fatalf("Retire 后不应返回 seq2: %+v", events)
	}
	if s.Stats().CorruptRetired != 1 {
		t.Fatalf("CorruptRetired=%d", s.Stats().CorruptRetired)
	}
}
