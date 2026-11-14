package spool

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
)

// recoverSegments 按文件名排序扫描所有段，构建索引并修正 meta 中的头指针。
//
// 规则（D4）：
//   - 活动段（最后一个）末尾的残尾截断，残尾不计缺口（从未被 Append 确认）。
//   - 非活动段中段损坏时保留损坏点之前的记录，剩余 seq 区间计入 CorruptRetired，
//     并截断该段，继续恢复其后各段。
//   - lastSeq ≤ ackThrough 的残留段（ACK 后崩溃于 unlink 前）直接删除，不计缺口。
//
// 返回保留下来的段与回收的字节数，并就地更新 m 的 next_sequence/ack_through/
// corrupt_retired/lost_tail。
func recoverSegments(fs fileOps, dir string, m *metaV2) ([]segment, uint64, error) {
	if m.Version == 0 {
		m.Version = 2
	}
	names, err := fs.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	var paths []string
	for _, name := range names {
		if _, ok := parseSegmentName(name); ok {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	// 文件名补零后字典序与 firstSeq 数值序一致。
	sort.Strings(paths)

	ack := m.AckThrough
	var segs []segment
	var reclaimed uint64
	for i, path := range paths {
		first, _ := parseSegmentName(filepath.Base(path))
		isActive := i == len(paths)-1
		seg, lastGood, err := scanSegment(fs, path, first, isActive)
		if err != nil {
			return nil, 0, err
		}
		if seg.lastSeq == 0 {
			// 空段只可能来自写失败/崩溃后的残留；活动段保留以便继续追加。
			if isActive {
				segs = append(segs, seg)
				continue
			}
			if err := fs.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
				reclaimed += uint64(seg.bytes)
				continue
			}
			continue
		}
		if seg.lastSeq != 0 && seg.lastSeq <= ack {
			if err := fs.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
				reclaimed += uint64(seg.bytes)
				continue
			}
			// 删除失败（例如 Windows 上句柄未释放）：保留，后续 ACK 重试。
			segs = append(segs, seg)
			continue
		}
		corruptTail := !isActive && lastGood < seg.bytes
		if corruptTail {
			w, err := fs.OpenAppend(path)
			if err != nil {
				return nil, 0, err
			}
			if err := w.Truncate(lastGood); err != nil {
				_ = w.Close()
				return nil, 0, err
			}
			if err := w.Sync(); err != nil {
				_ = w.Close()
				return nil, 0, err
			}
			_ = w.Close()
			seg.bytes = lastGood
			if i+1 < len(paths) {
				nextFirst, _ := parseSegmentName(filepath.Base(paths[i+1]))
				expected := seg.firstSeq
				if seg.lastSeq != 0 {
					expected = seg.lastSeq + 1
				}
				if ack+1 > expected {
					expected = ack + 1
				}
				if nextFirst > expected {
					m.CorruptRetired += nextFirst - expected
				}
			}
		}
		segs = append(segs, seg)
	}

	var maxRecovered uint64
	for _, seg := range segs {
		if seg.lastSeq > maxRecovered {
			maxRecovered = seg.lastSeq
		}
	}
	next := m.NextSequence
	if maxRecovered+1 > next {
		next = maxRecovered + 1
	}
	if ack+1 > next {
		next = ack + 1
	}
	if next == 0 {
		next = 1
	}
	// 掉电丢失：meta 记下的已分配序号高于「已确认或已恢复」的部分。
	// 无 fsync 时无法区分「从未写」与「写了但掉电丢失」，这里按上限计数。
	base := ack
	if maxRecovered > base {
		base = maxRecovered
	}
	if next > base+1 {
		m.LostTail += next - (base + 1)
	}
	m.AckThrough = ack
	m.NextSequence = next
	return segs, reclaimed, nil
}
