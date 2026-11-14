package transport

import (
	"io"
	"log/slog"
	"sync"
	"syscall"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// fakeQueue 是 Queue 的最小测试替身。
type fakeQueue struct {
	mu       sync.Mutex
	acked    []uint64
	retired  []uint64
	failNext bool
	stats    spool.Stats
}

func (q *fakeQueue) AppendFunc(build func(uint64) []byte) (spool.Event, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.failNext {
		q.failNext = false
		q.stats.WriteFailed++
		return spool.Event{Sequence: 9}, syscall.ENOSPC
	}
	return spool.Event{Sequence: 1, Data: build(1)}, nil
}

func (q *fakeQueue) Pending(after uint64, limit int) ([]spool.Event, error) { return nil, nil }

func (q *fakeQueue) ReadBatch(after uint64, maxCount, maxBytes int) ([]spool.Event, uint64, error) {
	return nil, after, nil
}

func (q *fakeQueue) Ack(through uint64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.acked = append(q.acked, through)
	return nil
}

func (q *fakeQueue) Retire(seq uint64, reason string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.retired = append(q.retired, seq)
	return nil
}

func (q *fakeQueue) Depth() int           { return 0 }
func (q *fakeQueue) LastAcked() uint64    { return 0 }
func (q *fakeQueue) NextSequence() uint64 { return 1 }
func (q *fakeQueue) Dropped() int         { return 0 }
func (q *fakeQueue) Stats() spool.Stats   { q.mu.Lock(); defer q.mu.Unlock(); return q.stats }
func (q *fakeQueue) Close() error         { return nil }

func TestHandleAckForwardsToQueue(t *testing.T) {
	q := &fakeQueue{}
	c := NewClient(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, q, "inst", "v", "darwin", "arm64")
	c.handleAck(42)
	if len(q.acked) != 1 || q.acked[0] != 42 {
		t.Fatalf("acked=%v", q.acked)
	}
}

func TestEnqueueWriteFailureIsCountedNotDroppedSilently(t *testing.T) {
	q := &fakeQueue{failNext: true}
	c := NewClient(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, q, "inst", "v", "darwin", "arm64")
	c.Enqueue(&agentv1.RuntimeEvent{EventId: "e"})
	if st := c.QueueStats(); st.WriteFailed != 1 {
		t.Fatalf("WriteFailed=%d", st.WriteFailed)
	}
}
