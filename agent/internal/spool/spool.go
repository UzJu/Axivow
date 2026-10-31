// Package spool 实现本地有界事件缓冲：单调序号、按 ACK 清理、容量受限时淘汰最旧。
// 该实现为内存版，语义与文件版一致（有界、序号、ACK 续传）；文件持久化后续按平台密钥接入。
package spool

import (
	"sync"
)

// Queue 是事件缓冲的最小接口：内存实现（Spool）与持久加密实现（FileSpool）
// 共用同一语义——单调序号、按 ACK 清理、有界淘汰并计数。
type Queue interface {
	AppendFunc(build func(seq uint64) []byte) Event
	Pending(after uint64, limit int) []Event
	Ack(through uint64)
	Depth() int
	LastAcked() uint64
	NextSequence() uint64
	Dropped() int
}

// Event 是缓冲中的一条事件及其序号。
type Event struct {
	Sequence uint64
	Data     []byte
}

// Spool 是有界、按序号追加、按 ACK 清理的事件缓冲。
type Spool struct {
	mu        sync.Mutex
	next      uint64 // 序号从 1 开始，0 表示"尚未 ACK 任何事件"
	lastAcked uint64
	events    []Event
	max       int
	dropped   int
}

// NewSpool 创建容量为 max 的缓冲。max<=0 视为无界（不推荐）。
func NewSpool(max int) *Spool {
	return &Spool{max: max, events: []Event{}, next: 1}
}

// Append 追加一条事件并分配单调序号。容量满时淘汰最旧未 ACK 事件并记录 dropped。
func (s *Spool) Append(data []byte) Event {
	return s.AppendFunc(func(uint64) []byte { return data })
}

// AppendFunc 在持有锁的情况下把分配到的序号交给 build 生成数据，避免序号与
// 序列化竞态（proto 序列号必须与 spool 序号一致，否则 ACK 无法推进）。
func (s *Spool) AppendFunc(build func(seq uint64) []byte) Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	seq := s.next
	ev := Event{Sequence: seq, Data: build(seq)}
	s.next++
	s.events = append(s.events, ev)
	if s.max > 0 && len(s.events) > s.max {
		s.events = s.events[len(s.events)-s.max:]
		s.dropped++
	}
	return ev
}

// Pending 返回序号大于 after 的事件，最多 limit 条（limit<=0 返回全部）。
func (s *Spool) Pending(after uint64, limit int) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Event
	for _, ev := range s.events {
		if ev.Sequence <= after {
			continue
		}
		out = append(out, ev)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// Ack 清理序号 <= throughSeq 的事件（表示已收到 Backend ACK）。
func (s *Spool) Ack(throughSeq uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if throughSeq > s.lastAcked {
		s.lastAcked = throughSeq
	}
	cut := 0
	for cut < len(s.events) && s.events[cut].Sequence <= throughSeq {
		cut++
	}
	if cut > 0 {
		s.events = s.events[cut:]
	}
}

// Depth 返回当前待 ACK 的事件数。
func (s *Spool) Depth() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.events)
}

// Dropped 返回因容量满而淘汰的事件数。
func (s *Spool) Dropped() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped
}

// LastAcked 返回已确认的最高连续序号，用于重连续传。
func (s *Spool) LastAcked() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAcked
}

// NextSequence 返回下一个将分配的序号。
func (s *Spool) NextSequence() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.next
}
