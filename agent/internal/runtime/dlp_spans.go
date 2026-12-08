package runtime

import (
	"sort"
	"unicode/utf8"
)

// maxDetectionSpans 限制同一 (field, category) 聚合上报的命中位置数量。
// count 仍是完整命中次数，超出上限只截断 spans。
const maxDetectionSpans = 20

// maxOffsetSegments 限制偏移映射的段数。命中极密集时映射退化为不可用，
// 此时不再记录 spans（宁可不报，也不报错误偏移）；脱敏本身不受影响。
const maxOffsetSegments = 4096

// syntheticOrigOffset 标记没有原文对应的合成片段（占位符、URL 脱敏 token）。
const syntheticOrigOffset = -1

// Span 是命中在字段原文中的位置：0-based rune 偏移，end 不含。
type Span struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// offsetSegment 描述改写文本的一段与字段原文的对应关系：
// 当前文本 [curStart, curStart+length) 来自原文 [origStart, origStart+length)；
// 合成片段（占位符等）的 origStart 为 syntheticOrigOffset。
type offsetSegment struct {
	curStart  int
	length    int
	origStart int
}

// offsetTracker 把“按规则逐步改写后的文本”偏移映射回字段原文字节偏移。
// 它按段而非逐字节记录，成本与命中数相关。
type offsetTracker struct {
	segs []offsetSegment
	size int // 当前文本长度
}

func newOffsetTracker(origLen int) *offsetTracker {
	t := &offsetTracker{size: origLen}
	if origLen > 0 {
		t.segs = []offsetSegment{{curStart: 0, length: origLen, origStart: 0}}
	}
	return t
}

// indexAt 返回覆盖 cur 的段下标；cur 必须落在某段内部或起点。
func (t *offsetTracker) indexAt(cur int) int {
	if cur < 0 || cur >= t.size {
		return -1
	}
	idx := sort.Search(len(t.segs), func(i int) bool {
		return t.segs[i].curStart+t.segs[i].length > cur
	})
	if idx >= len(t.segs) || cur < t.segs[idx].curStart {
		return -1
	}
	return idx
}

// mapRange 把当前文本区间 [cur0, cur1) 映射为原文字节区间。只有整段都来自
// 连续原文时才返回 ok；跨过合成片段或原文不连续时放弃，绝不猜偏移。
func (t *offsetTracker) mapRange(cur0, cur1 int) (int, int, bool) {
	if t == nil || cur0 < 0 || cur1 > t.size || cur0 >= cur1 {
		return 0, 0, false
	}
	origStart, origEnd := 0, 0
	pos := cur0
	first := true
	for pos < cur1 {
		idx := t.indexAt(pos)
		if idx < 0 {
			return 0, 0, false
		}
		seg := t.segs[idx]
		if seg.origStart < 0 {
			return 0, 0, false
		}
		segEnd := seg.curStart + seg.length
		if segEnd > cur1 {
			segEnd = cur1
		}
		origPos := seg.origStart + (pos - seg.curStart)
		if first {
			origStart = origPos
			first = false
		} else if origPos != origEnd {
			return 0, 0, false
		}
		origEnd = origPos + (segEnd - pos)
		pos = segEnd
	}
	return origStart, origEnd, true
}

// offsetBuilder 在改写文本的同时构造新的偏移映射；溢出时整体放弃映射。
type offsetBuilder struct {
	segs     []offsetSegment
	size     int
	overflow bool
}

// appendSeg 追加一段；超过 maxOffsetSegments 时标记溢出并丢弃已有段。
func (b *offsetBuilder) appendSeg(seg offsetSegment) {
	if b.overflow || seg.length <= 0 {
		return
	}
	if len(b.segs) >= maxOffsetSegments {
		b.overflow = true
		b.segs = nil
		b.size = 0
		return
	}
	if n := len(b.segs); n > 0 {
		last := &b.segs[n-1]
		if last.curStart+last.length == seg.curStart {
			if last.origStart < 0 && seg.origStart < 0 {
				last.length += seg.length
				b.size += seg.length
				return
			}
			if last.origStart >= 0 && seg.origStart == last.origStart+last.length {
				last.length += seg.length
				b.size += seg.length
				return
			}
		}
	}
	b.segs = append(b.segs, seg)
	b.size += seg.length
}

// copyRange 把旧映射中当前文本 [from, to) 原样写入新映射。
func (b *offsetBuilder) copyRange(t *offsetTracker, from, to int) {
	if b.overflow {
		return
	}
	if t == nil {
		b.overflow = true
		b.segs = nil
		b.size = 0
		return
	}
	if from < 0 {
		from = 0
	}
	if to > t.size {
		to = t.size
	}
	for pos := from; pos < to; {
		idx := t.indexAt(pos)
		if idx < 0 {
			b.overflow = true
			b.segs = nil
			b.size = 0
			return
		}
		seg := t.segs[idx]
		end := seg.curStart + seg.length
		if end > to {
			end = to
		}
		orig := seg.origStart
		if orig >= 0 {
			orig += pos - seg.curStart
		}
		b.appendSeg(offsetSegment{curStart: b.size, length: end - pos, origStart: orig})
		pos = end
	}
}

// synthetic 追加一段没有原文对应的合成内容（占位符/脱敏 token）。
func (b *offsetBuilder) synthetic(n int) {
	b.appendSeg(offsetSegment{curStart: b.size, length: n, origStart: syntheticOrigOffset})
}

// freeze 返回新映射；映射不可用时返回 nil（后续规则不再记录 spans）。
func (b *offsetBuilder) freeze() *offsetTracker {
	if b.overflow {
		return nil
	}
	return &offsetTracker{segs: b.segs, size: b.size}
}

// runeSpan 把原文字节区间换算为 rune 偏移的 Span；越界或空区间返回 false。
// 字段长度有扫描上限，前缀统计 rune 的成本可接受，且只在保留 span 时执行。
func runeSpan(text string, byteStart, byteEnd int) (Span, bool) {
	if byteStart < 0 || byteEnd > len(text) || byteStart >= byteEnd {
		return Span{}, false
	}
	return Span{
		Start: utf8.RuneCountInString(text[:byteStart]),
		End:   utf8.RuneCountInString(text[:byteEnd]),
	}, true
}
