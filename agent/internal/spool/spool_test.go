package spool

import "testing"

func TestSpoolSequenceAndAck(t *testing.T) {
	s := NewSpool(100)
	s.Append([]byte("a"))
	s.Append([]byte("b"))
	s.Append([]byte("c"))

	if s.Depth() != 3 {
		t.Fatalf("Depth=%d，期望 3", s.Depth())
	}
	if s.NextSequence() != 4 {
		t.Fatalf("NextSequence=%d，期望 4", s.NextSequence())
	}
	// Pending(0) 返回全部，序号单调递增。
	pending, err := s.Pending(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 3 {
		t.Fatalf("Pending(0)=%d，期望 3", len(pending))
	}
	for i, ev := range pending {
		if ev.Sequence != uint64(i+1) {
			t.Fatalf("序号不单调：%d 位置 seq=%d", i, ev.Sequence)
		}
	}
	// Ack 后清理。
	if err := s.Ack(2); err != nil {
		t.Fatal(err)
	}
	if s.Depth() != 1 {
		t.Fatalf("Ack(2) 后 Depth=%d，期望 1", s.Depth())
	}
	if p, _ := s.Pending(2, 0); len(p) != 1 || p[0].Sequence != 3 {
		t.Fatalf("Ack 后 Pending 错误：%+v", p)
	}
}

func TestSpoolBoundedDropsOldest(t *testing.T) {
	s := NewSpool(2)
	s.Append([]byte("a"))
	s.Append([]byte("b"))
	s.Append([]byte("c"))

	if s.Depth() != 2 {
		t.Fatalf("容量 2 下 Depth=%d", s.Depth())
	}
	if s.Dropped() != 1 {
		t.Fatalf("Dropped=%d，期望 1", s.Dropped())
	}
	pending, _ := s.Pending(0, 0)
	if len(pending) != 2 || pending[0].Sequence != 2 {
		t.Fatalf("淘汰后应保留最新 2 条：%+v", pending)
	}
}

func TestSpoolAckOutOfRangeAndRetire(t *testing.T) {
	s := NewSpool(10)
	s.Append([]byte("a"))
	s.Append([]byte("b"))
	if err := s.Ack(99); err != ErrAckOutOfRange {
		t.Fatalf("越界 ACK 应返回 ErrAckOutOfRange: %v", err)
	}
	if s.LastAcked() != 0 || s.Stats().AckRejected != 1 {
		t.Fatalf("越界 ACK 不得推进: %+v", s.Stats())
	}
	if err := s.Retire(1, "unmarshal_failed"); err != nil {
		t.Fatal(err)
	}
	if err := s.Retire(1, "unmarshal_failed"); err != nil {
		t.Fatal(err)
	}
	pending, _ := s.Pending(0, 0)
	if len(pending) != 1 || pending[0].Sequence != 2 {
		t.Fatalf("退休后不应返回 seq1: %+v", pending)
	}
	if s.Stats().CorruptRetired != 1 {
		t.Fatalf("CorruptRetired=%d", s.Stats().CorruptRetired)
	}
}

func TestSpoolReadBatchBudget(t *testing.T) {
	s := NewSpool(100)
	for i := 0; i < 20; i++ {
		s.Append(make([]byte, 100))
	}
	events, next, err := s.ReadBatch(0, 500, 350)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || next != 3 {
		t.Fatalf("len=%d next=%d", len(events), next)
	}
	if events, next, _ = s.ReadBatch(0, 2, 0); len(events) != 2 || next != 2 {
		t.Fatalf("maxCount 未生效: len=%d next=%d", len(events), next)
	}
}
