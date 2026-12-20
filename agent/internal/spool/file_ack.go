package spool

import (
	"errors"
	"os"
)

// Ack 推进持久化游标，并整段删除 lastSeq ≤ through 的旧段。
//   - through > nextSeq-1 越界：不推进、计入 AckRejected 并返回 ErrAckOutOfRange。
//   - through ≤ lastAcked：仍重试此前 unlink 失败的已覆盖段。
//   - 先持久化新 ACK 再删段，避免“段已删但 ACK 未落盘”在恢复时被误报为
//     LostTail；unlink 失败返回 error，游标已推进，下次 ACK/Append 重试。
func (s *FileSpool) Ack(through uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrQueueClosed
	}
	if s.nextSeq == 0 || through > s.nextSeq-1 {
		s.ackRejected++
		s.metaDirty = true
		s.persistMetaLocked()
		return ErrAckOutOfRange
	}
	if through <= s.lastAcked {
		// 上次 ACK 推进后 meta 落盘可能失败；此时必须先补写成功才能删段，
		// 否则会违反“先持久化 ACK 再删段”。
		if s.metaDirty {
			if err := s.saveMetaLocked(false); err != nil {
				return err
			}
		}
		return s.deleteCoveredLocked()
	}
	s.lastAcked = through
	s.metaDirty = true
	s.trimRetiredLocked()
	if err := s.saveMetaLocked(false); err != nil {
		return err
	}
	return s.deleteCoveredLocked()
}

// deleteCoveredLocked 删除所有 lastSeq ≤ lastAcked 的段。删段成功后才更新
// totalBytes 与索引；失败保留段位，后续 Ack/Append 重试。不写 meta（ACK 已在
// 推进时持久化）。
func (s *FileSpool) deleteCoveredLocked() error {
	var firstErr error
	for i := 0; i < len(s.segs); {
		seg := s.segs[i]
		if seg.lastSeq == 0 || seg.lastSeq > s.lastAcked {
			i++
			continue
		}
		if s.active != nil && i == len(s.segs)-1 {
			if err := s.active.sync(); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				s.segmentDirty = false
				_ = s.active.dropCache()
			}
			if err := s.active.close(); err != nil && firstErr == nil {
				firstErr = err
			}
			s.active = nil
			s.segmentDirty = false
		}
		if err := s.fs.Remove(seg.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			if firstErr == nil {
				firstErr = err
			}
			i++
			continue
		}
		s.totalBytes -= seg.bytes
		s.segs = append(s.segs[:i], s.segs[i+1:]...)
	}
	return firstErr
}

// trimRetiredLocked 裁剪已确认范围内的损坏序号，避免 meta 与内存集合无限增长。
func (s *FileSpool) trimRetiredLocked() {
	kept := s.corruptSeq[:0]
	for _, seq := range s.corruptSeq {
		if seq > s.lastAcked {
			kept = append(kept, seq)
		}
	}
	s.corruptSeq = kept
	for seq := range s.retired {
		if seq <= s.lastAcked {
			delete(s.retired, seq)
		}
	}
}

// Retire 把一条永远无法投递的记录标记为损坏并计数，并立即持久化 meta。
// 幂等；Pending/ReadBatch 不再返回该序号。单条损坏绝不删除整段。
func (s *FileSpool) Retire(seq uint64, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrQueueClosed
	}
	return s.retireLocked(seq)
}

// retireLocked 只标记单个 seq：内存 retired 集合 + corruptSeq 持久化列表。
// 超过 maxCorruptSeqs 时按环形保留最新序号（内存集合仍完整），不删除任何段。
func (s *FileSpool) retireLocked(seq uint64) error {
	if seq <= s.lastAcked {
		return nil
	}
	if _, ok := s.retired[seq]; ok {
		return nil
	}
	found := false
	for i := range s.segs {
		for _, rec := range s.segs[i].records {
			if rec.Seq == seq {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return nil
	}
	s.retireSeqLocked(seq)
	return s.saveMetaLocked(false)
}

// retireSeqLocked 记录一个损坏序号并计数；调用方负责持久化。
func (s *FileSpool) retireSeqLocked(seq uint64) {
	if _, ok := s.retired[seq]; ok {
		return
	}
	s.retired[seq] = struct{}{}
	s.corruptRetired++
	s.metaDirty = true
	if len(s.corruptSeq) < maxCorruptSeqs {
		s.corruptSeq = append(s.corruptSeq, seq)
		return
	}
	// 环形保留最新 maxCorruptSeqs 个；不得因超出上限删除整段。
	copy(s.corruptSeq, s.corruptSeq[1:])
	s.corruptSeq[len(s.corruptSeq)-1] = seq
}

// enforceLimitLocked 在超过容量时删除最旧的非活动段，未确认 seq 计入
// CapacityDropped。绝不改写 lastAcked（淘汰不是送达）。
func (s *FileSpool) enforceLimitLocked() {
	if s.maxBytes <= 0 || s.totalBytes <= s.maxBytes {
		return
	}
	for s.totalBytes > s.maxBytes && len(s.segs) > 1 {
		seg := s.segs[0]
		dropped := uint64(0)
		for _, rec := range seg.records {
			if rec.Seq <= s.lastAcked {
				continue
			}
			if _, ok := s.retired[rec.Seq]; ok {
				continue
			}
			dropped++
		}
		if err := s.fs.Remove(seg.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return
		}
		s.capacityDropped += dropped
		if dropped > 0 {
			s.metaDirty = true
		}
		s.totalBytes -= seg.bytes
		s.segs = s.segs[1:]
	}
}
