package spool

import "errors"

// ReadBatch 是字节预算批量读的唯一入口：按段顺序流式读取，每个段只打开一次；
// 达到 maxCount 或下一条会使累计 Data 字节超过 maxBytes 时立即返回，不再打开
// 后续段。首条记录无论多大都返回，避免大事件饿死队列。
//
// 只有完整读完的非活动段才释放页缓存；活动段在滚转/关闭时释放，部分读取或
// 读错误保留缓存，避免后端重试同一批事件时反复从磁盘回读。
// 单条 AEAD 校验失败的记录会退休（CorruptRetired++）并继续读取，不返回硬错误；
// 段文件无法打开等 I/O 故障返回已读部分 + error。
func (s *FileSpool) ReadBatch(after uint64, maxCount int, maxBytes int) ([]Event, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, after, ErrQueueClosed
	}
	nextAfter := after
	var out []Event
	total := 0
	for si := 0; si < len(s.segs); si++ {
		if maxCount > 0 && len(out) >= maxCount {
			return out, nextAfter, nil
		}
		seg := s.segs[si]
		if seg.lastSeq != 0 && seg.lastSeq <= after {
			continue // 整段都已被请求过的游标覆盖
		}
		if !s.segmentHasCandidateLocked(seg, after) {
			continue
		}
		f, err := s.fs.OpenRead(seg.path)
		if err != nil {
			return out, nextAfter, err
		}
		isActive := s.active != nil && si == len(s.segs)-1
		var corrupt []uint64
		stop := false
		for _, rec := range seg.records {
			if rec.Seq <= after {
				continue
			}
			if _, ok := s.retired[rec.Seq]; ok {
				continue
			}
			if maxCount > 0 && len(out) >= maxCount {
				stop = true
				break
			}
			data, derr := readRecordAt(s.aead, f, rec)
			if derr != nil {
				if errors.Is(derr, ErrRecordCorrupt) {
					corrupt = append(corrupt, rec.Seq)
					continue
				}
				_ = f.Close()
				return out, nextAfter, derr
			}
			if maxBytes > 0 && len(out) > 0 && total+len(data) > maxBytes {
				stop = true
				break
			}
			out = append(out, Event{Sequence: rec.Seq, Data: data})
			total += len(data)
			nextAfter = rec.Seq
		}
		if !isActive && !stop {
			_ = closeReadDroppingCache(f)
		} else {
			_ = f.Close()
		}
		for _, seq := range corrupt {
			if err := s.retireLocked(seq); err != nil {
				// meta 刷写失败不阻断读取：计数在内存中，周期刷写会重试。
				break
			}
		}
		if stop {
			return out, nextAfter, nil
		}
	}
	return out, nextAfter, nil
}

// segmentHasCandidateLocked 判断段内是否还有可能被读取的记录，避免为全已
// 覆盖的段打开文件。
func (s *FileSpool) segmentHasCandidateLocked(seg segment, after uint64) bool {
	for _, rec := range seg.records {
		if rec.Seq <= after {
			continue
		}
		if _, ok := s.retired[rec.Seq]; ok {
			continue
		}
		return true
	}
	return false
}
