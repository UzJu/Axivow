package spool

import (
	"sync"
)

// Queue 是事件缓冲的接口：内存实现（Spool）与持久加密实现（FileSpool）
// 共用同一语义——单调序号、按 ACK 清理、有界淘汰并分类计数。
type Queue interface {
	// AppendFunc 分配序号并写入一条记录；失败会消耗序号并计数。
	AppendFunc(build func(seq uint64) []byte) (Event, error)
	// Pending 等价于 ReadBatch(after, limit, 0)，仅为兼容保留。
	Pending(after uint64, limit int) ([]Event, error)
	// ReadBatch 按序号升序返回 seq>after 的记录，直到 maxCount 条或下一条
	// 会使累计 Data 字节超过 maxBytes。首条无论多大必返回。maxCount<=0 /
	// maxBytes<=0 表示不限制。nextAfter 为最后一条返回记录的序号。
	ReadBatch(after uint64, maxCount int, maxBytes int) (events []Event, nextAfter uint64, err error)
	// Ack 推进到 through；越界返回 ErrAckOutOfRange 且不推进。
	Ack(through uint64) error
	// Retire 退休一条永远无法投递的记录（损坏/无法解析）。
	Retire(seq uint64, reason string) error
	Depth() int
	LastAcked() uint64
	NextSequence() uint64
	Dropped() int
	Stats() Stats
	Close() error
}

// Event 是缓冲中的一条事件及其序号。
type Event struct {
	Sequence uint64
	Data     []byte
}

// Stats 是队列快照；所有覆盖缺口分类都必须可观测。
type Stats struct {
	Depth           int
	Bytes           int64
	OldestSequence  uint64
	NextSequence    uint64
	LastAcked       uint64
	Dropped         uint64 // 与 CapacityDropped 相同，兼容旧字段语义
	CapacityDropped uint64
	CorruptRetired  uint64
	LostTail        uint64
	WriteFailed     uint64
	AckRejected     uint64
	Unclean         bool
	Migrated        bool
	MigratedRecords uint64
}

// Spool 是有界、按序号追加、按 ACK 清理的内存事件缓冲，供离线模式与测试使用。
type Spool struct {
	mu             sync.Mutex
	next           uint64 // 序号从 1 开始，0 表示"尚未 ACK 任何事件"
	lastAcked      uint64
	events         []Event
	max            int
	dropped        uint64
	corruptRetired uint64
	ackRejected    uint64
	writeFailed    uint64
	closed         bool
}

// NewSpool 创建容量为 max 的缓冲。max<=0 视为无界（不推荐）。
func NewSpool(max int) *Spool {
	return &Spool{max: max, events: []Event{}, next: 1}
}

// Append 追加一条事件并分配单调序号。
func (s *Spool) Append(data []byte) Event {
	ev, _ := s.AppendFunc(func(uint64) []byte { return data })
	return ev
}

// AppendFunc 在持有锁的情况下把分配到的序号交给 build 生成数据，避免序号与
// 序列化竞态（proto 序列号必须与 spool 序号一致，否则 ACK 无法推进）。
func (s *Spool) AppendFunc(build func(seq uint64) []byte) (Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Event{}, ErrQueueClosed
	}
	seq := s.next
	s.next++
	data := build(seq)
	if data == nil {
		s.writeFailed++
		return Event{Sequence: seq}, ErrRecordEmpty
	}
	if len(data) > maxAppendPayload {
		s.writeFailed++
		return Event{Sequence: seq}, ErrPayloadTooLarge
	}
	ev := Event{Sequence: seq, Data: data}
	s.events = append(s.events, ev)
	if s.max > 0 && len(s.events) > s.max {
		drop := len(s.events) - s.max
		s.events = s.events[drop:]
		s.dropped += uint64(drop)
	}
	return ev, nil
}

// Pending 等价于 ReadBatch(after, limit, 0)。
func (s *Spool) Pending(after uint64, limit int) ([]Event, error) {
	events, _, err := s.ReadBatch(after, limit, 0)
	return events, err
}

// ReadBatch 实现字节预算批量读，语义与 FileSpool 一致。
func (s *Spool) ReadBatch(after uint64, maxCount int, maxBytes int) ([]Event, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, after, ErrQueueClosed
	}
	nextAfter := after
	var out []Event
	total := 0
	for _, ev := range s.events {
		if ev.Sequence <= after {
			continue
		}
		if maxCount > 0 && len(out) >= maxCount {
			break
		}
		if maxBytes > 0 && len(out) > 0 && total+len(ev.Data) > maxBytes {
			break
		}
		out = append(out, ev)
		total += len(ev.Data)
		nextAfter = ev.Sequence
	}
	return out, nextAfter, nil
}

// Ack 清理序号 <= throughSeq 的事件（表示已收到 Backend ACK）。
func (s *Spool) Ack(throughSeq uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrQueueClosed
	}
	if throughSeq <= s.lastAcked {
		return nil
	}
	if s.next == 0 || throughSeq > s.next-1 {
		s.ackRejected++
		return ErrAckOutOfRange
	}
	s.lastAcked = throughSeq
	cut := 0
	for cut < len(s.events) && s.events[cut].Sequence <= throughSeq {
		cut++
	}
	if cut > 0 {
		s.events = s.events[cut:]
	}
	return nil
}

// Retire 退休一条无法投递的事件；幂等。
func (s *Spool) Retire(seq uint64, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrQueueClosed
	}
	if seq <= s.lastAcked {
		return nil
	}
	for i, ev := range s.events {
		if ev.Sequence != seq {
			continue
		}
		s.events = append(s.events[:i], s.events[i+1:]...)
		s.corruptRetired++
		return nil
	}
	return nil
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
	return int(s.dropped)
}

// LastAcked 返回已确认的最高序号。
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

// Stats 返回内存队列快照。
func (s *Spool) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	bytes := int64(0)
	var oldest uint64
	for _, ev := range s.events {
		bytes += int64(len(ev.Data))
		if oldest == 0 || ev.Sequence < oldest {
			oldest = ev.Sequence
		}
	}
	return Stats{
		Depth:           len(s.events),
		Bytes:           bytes,
		OldestSequence:  oldest,
		NextSequence:    s.next,
		LastAcked:       s.lastAcked,
		Dropped:         s.dropped,
		CapacityDropped: s.dropped,
		CorruptRetired:  s.corruptRetired,
		WriteFailed:     s.writeFailed,
		AckRejected:     s.ackRejected,
	}
}

// Close 关闭内存队列；之后的写入/读取返回 ErrQueueClosed。
func (s *Spool) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.events = nil
	return nil
}

var _ Queue = (*Spool)(nil)
var _ Queue = (*FileSpool)(nil)
