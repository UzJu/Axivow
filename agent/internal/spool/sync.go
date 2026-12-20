package spool

// Sync makes a handoff from another durable source safe before deleting it.
// Periodic sync settings still apply to ordinary in-process observations.
func (s *FileSpool) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrQueueClosed
	}
	if s.active != nil {
		if err := s.active.sync(); err != nil {
			return err
		}
		s.segmentDirty = false
	}
	return s.saveMetaLocked(false)
}

func (s *Spool) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrQueueClosed
	}
	return nil
}

// rollbackSyncFailureLocked 撤销一条已写入但 fsync 失败的记录。调用时该记录
// 尚未登记到段索引，因此只需回退文件长度；回滚后关闭当前段并让下一条记录从
// 新段开始，避免已消耗的序号在段内形成空洞使恢复扫描截断后续记录。无法回滚
// 时丢弃活动段，未确认记录按损坏退休，保证失败序号不会以“已入队”的形式出现。
func (s *FileSpool) rollbackSyncFailureLocked(offset int64) {
	if s.active == nil || len(s.segs) == 0 {
		return
	}
	if err := s.active.truncate(offset); err != nil {
		s.poisonActiveLocked()
		return
	}
	s.segs[len(s.segs)-1].bytes = s.active.size
	_ = s.active.close()
	s.active = nil
	s.segmentDirty = false
}
