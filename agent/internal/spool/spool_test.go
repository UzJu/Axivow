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
	pending := s.Pending(0, 0)
	if len(pending) != 3 {
		t.Fatalf("Pending(0)=%d，期望 3", len(pending))
	}
	for i, ev := range pending {
		if ev.Sequence != uint64(i+1) {
			t.Fatalf("序号不单调：%d 位置 seq=%d", i, ev.Sequence)
		}
	}
	// Ack 后清理。
	s.Ack(2)
	if s.Depth() != 1 {
		t.Fatalf("Ack(2) 后 Depth=%d，期望 1", s.Depth())
	}
	if p := s.Pending(2, 0); len(p) != 1 || p[0].Sequence != 3 {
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
	pending := s.Pending(0, 0)
	if len(pending) != 2 || pending[0].Sequence != 2 {
		t.Fatalf("淘汰后应保留最新 2 条：%+v", pending)
	}
}
