package spool

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoverTruncatesTornTailAndKeepsAllCompleteRecords(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFileSpoolWithOptions(dir, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	const n = 10
	for i := 0; i < n; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	seg := singleSegmentPath(t, dir)
	before, err := os.Stat(seg)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟掉电：只落盘 8 字节 seq，缺 4 字节长度与正文。
	f, err := os.OpenFile(seg, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	recovered := openTestFileSpool(t, dir)
	if got := recovered.Depth(); got != n {
		t.Fatalf("恢复后 Depth=%d，期望 %d", got, n)
	}
	after, err := os.Stat(seg)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() {
		t.Fatalf("残尾未截断：%d → %d", before.Size(), after.Size())
	}
	pending, err := recovered.Pending(0, 0)
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != n {
		t.Fatalf("Pending=%d，期望 %d", len(pending), n)
	}
	for i, ev := range pending {
		if ev.Sequence != uint64(i+1) || string(ev.Data) != "payload" {
			t.Fatalf("第 %d 条错位: seq=%d data=%q", i, ev.Sequence, ev.Data)
		}
	}
	if st := recovered.Stats(); st.CorruptRetired != 0 || st.CapacityDropped != 0 {
		t.Fatalf("残尾不得计为缺口: %+v", st)
	}
}

func TestRecoverMidSegmentCorruptionCountsGapAndKeepsLaterSegments(t *testing.T) {
	dir := t.TempDir()
	aead := newTestAEAD(t)
	if err := os.WriteFile(filepath.Join(dir, keyFileName), testKey(), 0o600); err != nil {
		t.Fatal(err)
	}
	// 段1: seq1 合法 + seq2 头部 length=1 + seq3 合法；段2: seq4/seq5 合法。
	rec1, _ := encodeRecord(aead, 1, []byte("a"))
	rec3, _ := encodeRecord(aead, 3, []byte("c"))
	rec4, _ := encodeRecord(aead, 4, []byte("d"))
	rec5, _ := encodeRecord(aead, 5, []byte("e"))
	bad := make([]byte, recordHeaderSize+1)
	binary.BigEndian.PutUint64(bad[0:8], 2)
	binary.BigEndian.PutUint32(bad[8:12], 1)
	seg1Data := append(append(append([]byte{}, rec1...), bad...), rec3...)
	seg2Data := append(append([]byte{}, rec4...), rec5...)
	if err := os.WriteFile(segmentPath(dir, 1), seg1Data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(segmentPath(dir, 4), seg2Data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveMetaAtomic(realFS(), dir, metaV2{Version: 2, NextSequence: 6, Clean: true}); err != nil {
		t.Fatal(err)
	}

	s := openTestFileSpool(t, dir)
	pending, err := s.Pending(0, 0)
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != 3 || pending[0].Sequence != 1 || pending[1].Sequence != 4 || pending[2].Sequence != 5 {
		t.Fatalf("恢复结果错误: %+v", pending)
	}
	if st := s.Stats(); st.CorruptRetired != 2 {
		t.Fatalf("seq2/seq3 应计为损坏缺口: %+v", st)
	}
	// 段1 被截断到第一条记录。
	info, err := os.Stat(segmentPath(dir, 1))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(len(rec1)) {
		t.Fatalf("段1 未截断到 %d，实际 %d", len(rec1), info.Size())
	}
}

func TestRecoverCountsLostTailAfterUncleanShutdown(t *testing.T) {
	dir := t.TempDir()
	aead := newTestAEAD(t)
	if err := os.WriteFile(filepath.Join(dir, keyFileName), testKey(), 0o600); err != nil {
		t.Fatal(err)
	}
	rec1, _ := encodeRecord(aead, 1, []byte("a"))
	if err := os.WriteFile(segmentPath(dir, 1), rec1, 0o600); err != nil {
		t.Fatal(err)
	}
	// meta 记录 4 个已分配序号，但只有 seq1 落盘：seq2..4 计为掉电丢失。
	if err := saveMetaAtomic(realFS(), dir, metaV2{Version: 2, NextSequence: 5, Clean: false}); err != nil {
		t.Fatal(err)
	}
	s := openTestFileSpool(t, dir)
	st := s.Stats()
	if !st.Unclean {
		t.Fatal("非正常关闭必须标记 Unclean")
	}
	if st.LostTail != 3 {
		t.Fatalf("LostTail=%d，期望 3", st.LostTail)
	}
	if st.NextSequence != 5 {
		t.Fatalf("NextSequence=%d，期望 5", st.NextSequence)
	}
}
