package transport

import (
	"io"
	"log/slog"
	"strings"
	"sync"
	"syscall"
	"testing"

	"google.golang.org/protobuf/proto"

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
	// 只带 max-seq 的旧式 ACK 保持全量确认语义。
	c.handleAck(&agentv1.AgentAck{AcknowledgedThroughSequence: 42})
	if len(q.acked) != 1 || q.acked[0] != 42 {
		t.Fatalf("acked=%v", q.acked)
	}
}

// sendTestEvents 通过真实内存队列入队并 flush，建立 event_id→sequence 映射。
func sendTestEvents(t *testing.T, c *Client, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := c.Enqueue(&agentv1.RuntimeEvent{EventId: id, NativeEventName: "PreToolUse"}); err != nil {
			t.Fatalf("Enqueue(%s): %v", id, err)
		}
	}
	if _, _, err := c.flush(&recordingStream{}, 0); err != nil {
		t.Fatalf("flush: %v", err)
	}
}

func newAckTestClient() (*Client, *spool.Spool) {
	sp := spool.NewSpool(100)
	c := NewClient(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, sp, "inst", "v", "darwin", "arm64")
	return c, sp
}

// 全量 ACK（accepted ids 覆盖整批）必须继续推进到 max-seq，保持现有后端行为。
func TestHandleAckFullAcceptAdvancesToMax(t *testing.T) {
	c, sp := newAckTestClient()
	sendTestEvents(t, c, "a", "b", "c")
	c.handleAck(&agentv1.AgentAck{
		AcceptedEventIds:            []string{"a", "b", "c"},
		AcknowledgedThroughSequence: 3,
	})
	if sp.LastAcked() != 3 || sp.Depth() != 0 {
		t.Fatalf("last=%d depth=%d，期望全量确认", sp.LastAcked(), sp.Depth())
	}
}

// max-seq 覆盖到 3，但 accepted 只含 a/b：缺失的 c 不得被连带删除。
func TestHandleAckStopsAtMissingEventID(t *testing.T) {
	c, sp := newAckTestClient()
	sendTestEvents(t, c, "a", "b", "c")
	c.handleAck(&agentv1.AgentAck{
		AcceptedEventIds:            []string{"a", "b"},
		AcknowledgedThroughSequence: 3,
	})
	if sp.LastAcked() != 2 {
		t.Fatalf("LastAcked=%d，期望停在缺失事件之前（2）", sp.LastAcked())
	}
	if sp.Depth() != 1 {
		t.Fatalf("缺失事件被连带删除，Depth=%d", sp.Depth())
	}
}

// rejected 事件必须被回收并计入覆盖缺口，游标不得越过它。
func TestHandleAckRejectedStopsCursorAndReportsGap(t *testing.T) {
	c, sp := newAckTestClient()
	sendTestEvents(t, c, "a", "b", "c")
	c.handleAck(&agentv1.AgentAck{
		AcceptedEventIds:            []string{"a", "b"},
		AcknowledgedThroughSequence: 3,
		Rejected: []*agentv1.AckRejection{{
			EventId: "c", Reason: "schema_invalid",
		}},
	})
	if sp.LastAcked() != 2 {
		t.Fatalf("LastAcked=%d，期望停在 rejected 事件之前（2）", sp.LastAcked())
	}
	if sp.Stats().CorruptRetired != 1 {
		t.Fatalf("rejected 事件未回收: %+v", sp.Stats())
	}
	// 缺口事件必须可观测，并带拒绝原因（不携带正文）。
	events, _, err := sp.ReadBatch(0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range events {
		var re agentv1.RuntimeEvent
		if protoUnmarshal(ev.Data, &re) != nil {
			continue
		}
		if re.GetNativeEventName() != "spool.ack_rejected" {
			continue
		}
		found = true
		fields := re.GetNormalizedFields().AsMap()
		if fields["rejected_count"] != float64(1) {
			t.Fatalf("rejected_count=%v", fields["rejected_count"])
		}
		if reasons, _ := fields["rejected_reason"].(string); !strings.Contains(reasons, "schema_invalid") {
			t.Fatalf("rejected_reason=%q", reasons)
		}
	}
	if !found {
		t.Fatal("未上报 spool.ack_rejected 覆盖缺口")
	}
}

// protoUnmarshal 是测试内的小包装，避免测试直接依赖 proto 包别名。
func protoUnmarshal(data []byte, msg *agentv1.RuntimeEvent) error {
	return proto.Unmarshal(data, msg)
}

func TestEnqueueWriteFailureIsCountedNotDroppedSilently(t *testing.T) {
	q := &fakeQueue{failNext: true}
	c := NewClient(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, q, "inst", "v", "darwin", "arm64")
	c.Enqueue(&agentv1.RuntimeEvent{EventId: "e"})
	if st := c.QueueStats(); st.WriteFailed != 1 {
		t.Fatalf("WriteFailed=%d", st.WriteFailed)
	}
}
