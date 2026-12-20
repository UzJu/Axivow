package spool

import "time"

// Pending 是 ReadBatch(after, limit, 0) 的薄包装，保留给旧调用方。
func (s *FileSpool) Pending(after uint64, limit int) ([]Event, error) {
	events, _, err := s.ReadBatch(after, limit, 0)
	return events, err
}

// Stats 返回队列快照。
func (s *FileSpool) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	depth, oldest := s.depthAndOldestLocked()
	return Stats{
		Depth:           depth,
		Bytes:           s.totalBytes,
		OldestSequence:  oldest,
		NextSequence:    s.nextSeq,
		LastAcked:       s.lastAcked,
		Dropped:         s.capacityDropped,
		CapacityDropped: s.capacityDropped,
		CorruptRetired:  s.corruptRetired,
		LostTail:        s.lostTail,
		WriteFailed:     s.writeFailed,
		AckRejected:     s.ackRejected,
		Unclean:         s.unclean,
		Migrated:        s.migrated,
		MigratedRecords: s.migratedRecords,
	}
}

// Close 刷写活动段、写 Clean=true 并释放单实例锁。
func (s *FileSpool) Close() error {
	s.closeOnce.Do(func() { close(s.stopCh) })
	s.wg.Wait()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	var firstErr error
	if s.active != nil {
		if err := s.active.sync(); err != nil {
			firstErr = err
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
	if err := s.saveMetaLocked(true); err != nil && firstErr == nil {
		firstErr = err
	}
	release := s.release
	s.release = nil
	s.mu.Unlock()
	if release != nil {
		if err := release(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Depth 返回当前待 ACK 的事件数。
func (s *FileSpool) Depth() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	depth, _ := s.depthAndOldestLocked()
	return depth
}

// Dropped 返回因容量满而淘汰的事件数。
func (s *FileSpool) Dropped() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.capacityDropped > uint64(^uint(0)>>1) {
		return int(^uint(0) >> 1)
	}
	return int(s.capacityDropped)
}

// LastAcked 返回 Backend 已确认的最高序号。
func (s *FileSpool) LastAcked() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAcked
}

// NextSequence 返回下一个将分配的序号。
func (s *FileSpool) NextSequence() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextSeq
}

func (s *FileSpool) depthAndOldestLocked() (int, uint64) {
	depth := 0
	var oldest uint64
	for _, seg := range s.segs {
		for _, rec := range seg.records {
			if rec.Seq <= s.lastAcked {
				continue
			}
			if _, ok := s.retired[rec.Seq]; ok {
				continue
			}
			depth++
			if oldest == 0 || rec.Seq < oldest {
				oldest = rec.Seq
			}
		}
	}
	return depth, oldest
}

func (s *FileSpool) saveMetaLocked(clean bool) error {
	m := metaV2{
		Version:         2,
		NextSequence:    s.nextSeq,
		AckThrough:      s.lastAcked,
		CapacityDropped: s.capacityDropped,
		CorruptRetired:  s.corruptRetired,
		LostTail:        s.lostTail,
		WriteFailed:     s.writeFailed,
		AckRejected:     s.ackRejected,
		CorruptSeqs:     append([]uint64(nil), s.corruptSeq...),
		Clean:           clean,
	}
	if err := saveMetaAtomic(s.fs, s.dir, m); err != nil {
		// 写盘失败：保留 dirty 标记，由下一周期或下次显式刷写重试。
		s.metaDirty = true
		return err
	}
	s.metaDirty = false
	return nil
}

// persistMetaLocked 是热路径的 best-effort 元数据刷写；失败不阻断 append，
// 失败时保留 metaDirty 供周期同步重试。
func (s *FileSpool) persistMetaLocked() {
	_ = s.saveMetaLocked(false)
}

// syncLoop 按 sync_interval 周期性刷写有变化的活动段与元数据；空闲时不产生
// 任何磁盘同步。成功后才清除对应 dirty 标记，失败保留以便下个周期重试。
func (s *FileSpool) syncLoop() {
	defer s.wg.Done()
	for {
		s.mu.Lock()
		interval := s.syncInterval
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return
		}
		wait := interval
		if wait <= 0 {
			wait = time.Second // 配置为 0 时只轮询是否关闭
		}
		select {
		case <-s.stopCh:
			return
		case <-time.After(wait):
		}
		s.mu.Lock()
		if !s.closed && s.syncInterval > 0 {
			if s.segmentDirty && s.active != nil {
				if err := s.active.sync(); err == nil {
					s.segmentDirty = false
				}
			}
			if s.metaDirty {
				s.persistMetaLocked()
			}
		}
		s.mu.Unlock()
	}
}
