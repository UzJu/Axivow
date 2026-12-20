package spool

import (
	"errors"
	"os"
)

// AppendFunc 在锁内分配序号并调用 build，然后加密追加到活动段。
// 返回 nil error 表示记录已完整写入（write(2) 无短写）；SyncEach 下同时完成
// fsync。任何失败都消耗序号、计入 WriteFailed，且该 seq 不会出现在 Pending。
func (s *FileSpool) AppendFunc(build func(seq uint64) []byte) (Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Event{}, ErrQueueClosed
	}
	seq := s.nextSeq
	s.nextSeq++
	s.metaDirty = true
	payload := build(seq)
	if len(payload) > maxAppendPayload {
		s.writeFailed++
		s.persistMetaLocked()
		return Event{Sequence: seq}, ErrPayloadTooLarge
	}
	rec, err := encodeRecord(s.aead, seq, payload)
	if err != nil {
		s.writeFailed++
		s.persistMetaLocked()
		return Event{Sequence: seq}, err
	}
	// 重试此前 unlink 失败的已覆盖段；失败不影响本次 append。
	_ = s.deleteCoveredLocked()
	if err := s.prepareAppendLocked(seq, len(rec)); err != nil {
		s.writeFailed++
		s.persistMetaLocked()
		return Event{Sequence: seq}, err
	}
	offset := s.active.size
	wasDirty := s.segmentDirty
	if err := s.active.append(rec); err != nil {
		s.writeFailed++
		if errors.Is(err, ErrSegmentPoisoned) {
			s.poisonActiveLocked()
		} else {
			// 写失败会在当前段留下序号空洞；严格恢复要求段内 seq 连续，
			// 因此关闭当前段，下一条记录从新段开始（跨段空洞允许）。
			s.rollAfterFailedWriteLocked()
		}
		s.persistMetaLocked()
		return Event{Sequence: seq}, err
	}
	s.segmentDirty = true
	if s.syncMode == SyncEach {
		if err := s.active.sync(); err != nil {
			// 记录已写入但未持久化：回滚本记录并计为写失败，避免把无法
			// 保证落盘的事件当作已入队（否则崩溃后会静默丢失）。
			s.writeFailed++
			s.rollbackSyncFailureLocked(offset)
			if s.active != nil {
				// 回滚成功恢复到写入前状态：保留写入前的 dirty 状态。
				s.segmentDirty = wasDirty
			}
			s.persistMetaLocked()
			return Event{Sequence: seq}, err
		}
		s.segmentDirty = false
	}
	seg := &s.segs[len(s.segs)-1]
	if seg.firstSeq == 0 {
		seg.firstSeq = seq
	}
	seg.records = append(seg.records, recordMeta{
		Seq:    seq,
		Offset: offset,
		Length: int32(len(rec) - recordHeaderSize),
	})
	seg.lastSeq = seq
	seg.bytes = s.active.size
	s.totalBytes += int64(len(rec))
	s.enforceLimitLocked()
	return Event{Sequence: seq}, nil
}

// prepareAppendLocked 保证有可写活动段；写满时 fsync、释放页缓存、关闭并滚到新段。
func (s *FileSpool) prepareAppendLocked(seq uint64, recLen int) error {
	if s.active != nil {
		seg := &s.segs[len(s.segs)-1]
		if seg.bytes == 0 || seg.bytes+int64(recLen) <= s.segmentBytes {
			return nil
		}
		if err := s.active.sync(); err != nil {
			return err
		}
		s.segmentDirty = false
		_ = s.active.dropCache()
		if err := s.active.close(); err != nil {
			return err
		}
		s.active = nil
		s.persistMetaLocked()
	}
	return s.newActiveSegmentLocked(seq)
}

func (s *FileSpool) newActiveSegmentLocked(firstSeq uint64) error {
	path := segmentPath(s.dir, firstSeq)
	w, err := newSegmentWriter(s.fs, path)
	if err != nil {
		return err
	}
	s.segs = append(s.segs, segment{firstSeq: firstSeq, path: path, bytes: w.size})
	s.active = w
	s.segmentDirty = false
	return nil
}

// rollAfterFailedWriteLocked 在写失败后关闭当前段（若段内已有记录），让下一条
// 记录从新段开始。段内 seq 保持连续，恢复时可用严格等式校验帧头；跨段空洞
// 由 WriteFailed 计数解释。空段直接删除，避免留下与首条记录序号不一致的段名。
func (s *FileSpool) rollAfterFailedWriteLocked() {
	if s.active == nil || len(s.segs) == 0 {
		return
	}
	seg := s.segs[len(s.segs)-1]
	_ = s.active.close()
	s.active = nil
	s.segmentDirty = false
	if len(seg.records) > 0 || seg.bytes > 0 {
		return // 保留已写入的完整记录，下次 append 会创建新段
	}
	if err := s.fs.Remove(seg.path); err == nil || errors.Is(err, os.ErrNotExist) {
		s.totalBytes -= seg.bytes
		s.segs = s.segs[:len(s.segs)-1]
	}
	// 删除失败时保留空段；恢复时会丢弃空段，不影响严格校验。
}

// poisonActiveLocked 在短写回滚失败时丢弃活动段：其未确认记录计为损坏缺口。
// 损坏序号写入 corruptSeq 并随 meta 持久化；只有文件真正删除后才从索引移除。
func (s *FileSpool) poisonActiveLocked() {
	if s.active == nil || len(s.segs) == 0 {
		return
	}
	seg := s.segs[len(s.segs)-1]
	_ = s.active.close()
	s.active = nil
	s.segmentDirty = false
	for _, rec := range seg.records {
		if rec.Seq <= s.lastAcked {
			continue
		}
		s.retireSeqLocked(rec.Seq)
	}
	if err := s.fs.Remove(seg.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		// 文件仍在：保留索引但记录已退休，跳过投递；重启后 corruptSeq 仍标记它们。
		return
	}
	s.totalBytes -= seg.bytes
	s.segs = s.segs[:len(s.segs)-1]
}
