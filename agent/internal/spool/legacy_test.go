package spool

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// legacyLogFrames 生成 n 条 v1 帧（无 AAD）。
func legacyLogFrames(t *testing.T, n int) []byte {
	t.Helper()
	aead := newTestAEAD(t)
	var buf []byte
	for i := 1; i <= n; i++ {
		nonce := make([]byte, aead.NonceSize())
		for j := range nonce {
			nonce[j] = byte(i + j)
		}
		body := append(append([]byte{}, nonce...), aead.Seal(nil, nonce, []byte("payload"), nil)...)
		header := make([]byte, recordHeaderSize)
		binary.BigEndian.PutUint64(header[0:8], uint64(i))
		binary.BigEndian.PutUint32(header[8:12], uint32(len(body)))
		buf = append(buf, header...)
		buf = append(buf, body...)
	}
	return buf
}

// writeLegacyQueue 写入 n 条 v1 帧（无 AAD）和 v1 meta。
func writeLegacyQueue(t *testing.T, dir string, n int, lastAcked uint64) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, keyFileName), testKey(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, legacyQueueLog), legacyLogFrames(t, n), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, metaFileName), v1MetaJSON(t, lastAcked, uint64(n+1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func v1MetaJSON(t *testing.T, lastAcked, nextSeq uint64) []byte {
	t.Helper()
	raw, err := json.Marshal(legacyMeta{LastAcked: lastAcked, NextSeq: nextSeq})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestMigrateLegacyQueueLogKeepsRecordsAndArchivesOriginal(t *testing.T) {
	dir := t.TempDir()
	writeLegacyQueue(t, dir, 5, 2)
	s := openTestFileSpool(t, dir)
	if s.LastAcked() != 2 || s.NextSequence() != 6 {
		t.Fatalf("游标未迁移: last=%d next=%d", s.LastAcked(), s.NextSequence())
	}
	if !s.Stats().Migrated {
		t.Fatal("迁移后 Stats.Migrated 必须为 true")
	}
	pending, err := s.Pending(2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 3 || pending[0].Sequence != 3 {
		t.Fatalf("迁移后 Pending=%+v", pending)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(entries, "queue.log.v1") || !contains(entries, "queue.meta.v1") {
		t.Fatalf("必须保留回滚备份: %v", entries)
	}
	// 迁移动用了独立段，必须可由新实现继续读取。
	if got := s.Depth(); got != 3 {
		t.Fatalf("Depth=%d", got)
	}
}

func TestMigrateLegacyTruncatesTornTail(t *testing.T) {
	dir := t.TempDir()
	writeLegacyQueue(t, dir, 5, 0)
	logPath := filepath.Join(dir, legacyQueueLog)
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte{1, 2, 3, 4, 5, 6, 7}); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	s := openTestFileSpool(t, dir)
	pending, err := s.Pending(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 5 {
		t.Fatalf("残尾迁移后完整记录数=%d，期望 5", len(pending))
	}
	if st := s.Stats(); st.CorruptRetired != 0 || st.LostTail != 0 {
		t.Fatalf("残尾不得计为缺口: %+v", st)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(entries, "queue.log.v1") {
		t.Fatalf("必须保留回滚备份: %v", entries)
	}
}

func TestMigrateLegacySkipsWhenSegmentsExist(t *testing.T) {
	dir := t.TempDir()
	writeLegacyQueue(t, dir, 3, 0)
	if err := os.WriteFile(segmentPath(dir, 1), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	migrated, _, err := migrateLegacy(context.Background(), realFS(), dir, 1<<20, newTestAEAD(t))
	if !errors.Is(err, ErrLegacyResidue) {
		t.Fatalf("残留分段必须明确报错而不是静默跳过: migrated=%v err=%v", migrated, err)
	}
	if _, err := os.Stat(filepath.Join(dir, legacyQueueLog)); err != nil {
		t.Fatalf("原文件必须保留: %v", err)
	}
}

func TestMigrateLegacyReencryptsWithAAD(t *testing.T) {
	dir := t.TempDir()
	writeLegacyQueue(t, dir, 5, 0)
	s := openTestFileSpool(t, dir)
	aead := newTestAEAD(t)
	seg := singleSegmentPath(t, dir)
	scanned, _, err := scanSegment(realFS(), seg, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	rec := scanned.records[0]
	f, err := os.Open(seg)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	raw := make([]byte, recordHeaderSize+int(rec.Length))
	if _, err := f.ReadAt(raw, rec.Offset); err != nil {
		t.Fatal(err)
	}
	nonce := raw[recordHeaderSize : recordHeaderSize+aead.NonceSize()]
	ct := raw[recordHeaderSize+aead.NonceSize():]
	if _, err := aead.Open(nil, nonce, ct, nil); err == nil {
		t.Fatal("迁移后的记录不得再以 AAD=nil 解密")
	}
	// 迁移后仍可被正常读取（AAD=帧头）。
	events, _, err := s.ReadBatch(0, 0, 0)
	if err != nil || len(events) != 5 {
		t.Fatalf("迁移后读取失败: len=%d err=%v", len(events), err)
	}
}

func TestMigrateLegacySkipsAckedRecords(t *testing.T) {
	dir := t.TempDir()
	writeLegacyQueue(t, dir, 6, 4)
	migrated, records, err := migrateLegacy(context.Background(), realFS(), dir, 1<<20, newTestAEAD(t))
	if err != nil {
		t.Fatal(err)
	}
	if !migrated || records != 2 {
		t.Fatalf("migrated=%v records=%d，期望只迁移 2 条未确认记录", migrated, records)
	}
	seg := singleSegmentPath(t, dir)
	scanned, _, err := scanSegment(realFS(), seg, 5, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(scanned.records) != 2 || scanned.records[0].Seq != 5 || scanned.records[1].Seq != 6 {
		t.Fatalf("新段必须只含未确认记录，实际 %+v", scanned.records)
	}
}

func TestMigrateLegacyRespectsCanceledContext(t *testing.T) {
	dir := t.TempDir()
	writeLegacyQueue(t, dir, 5, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := migrateLegacy(ctx, realFS(), dir, 1<<20, newTestAEAD(t))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("期望 context.Canceled，实际 %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, legacyQueueLog)); err != nil {
		t.Fatalf("取消后原文件必须保留: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if _, ok := parseSegmentName(e.Name()); ok {
			t.Fatalf("取消后不得留下分段: %v", e.Name())
		}
	}
}

func TestOpenFileSpoolMigrationHonorsCanceledOptionsContext(t *testing.T) {
	dir := t.TempDir()
	writeLegacyQueue(t, dir, 3, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	opts := testOptions()
	opts.Context = ctx
	if _, err := openFileSpool(realFS(), dir, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("打开队列必须把取消传进迁移，实际 %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, legacyQueueLog)); err != nil {
		t.Fatalf("取消后原文件必须保留: %v", err)
	}
}

func TestMigrateLegacyFailsOnCorruptRecordAndPreservesOriginal(t *testing.T) {
	dir := t.TempDir()
	writeLegacyQueue(t, dir, 3, 0)
	// 损坏第二条记录的密文：迁移必须明确失败，而不是静默丢数据。
	scanned, _, err := scanLegacySegment(realFS(), filepath.Join(dir, legacyQueueLog))
	if err != nil {
		t.Fatal(err)
	}
	target := scanned.records[1]
	f, err := os.OpenFile(filepath.Join(dir, legacyQueueLog), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := f.ReadAt(b[:], target.Offset+recordHeaderSize+12); err != nil {
		f.Close()
		t.Fatal(err)
	}
	b[0] ^= 0xff
	if _, err := f.WriteAt(b[:], target.Offset+recordHeaderSize+12); err != nil {
		f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	if _, err := OpenFileSpoolWithOptions(dir, testOptions()); err == nil {
		t.Fatal("损坏记录必须让迁移失败")
	}
	if _, err := os.Stat(filepath.Join(dir, legacyQueueLog)); err != nil {
		t.Fatalf("迁移失败必须保留原文件: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if _, ok := parseSegmentName(e.Name()); ok {
			t.Fatalf("迁移失败不得留下分段: %v", e.Name())
		}
	}
}
