package transport

import (
	"bytes"
	"io"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// recordingStream captures what flush sends without a live connection.
type recordingStream struct {
	grpc.ClientStream
	msgs []*agentv1.AgentMessage
}

func (r *recordingStream) Send(m *agentv1.AgentMessage) error {
	r.msgs = append(r.msgs, m)
	return nil
}

func (r *recordingStream) Recv() (*agentv1.BackendMessage, error) { return nil, io.EOF }

// staticQueue serves a fixed set of serialized events.
type staticQueue struct {
	events []spool.Event
}

func (q *staticQueue) AppendFunc(func(uint64) []byte) spool.Event { return spool.Event{} }
func (q *staticQueue) Ack(uint64)                                 {}
func (q *staticQueue) Depth() int                                 { return len(q.events) }
func (q *staticQueue) LastAcked() uint64                          { return 0 }
func (q *staticQueue) NextSequence() uint64                       { return 0 }
func (q *staticQueue) Dropped() int                               { return 0 }

func (q *staticQueue) Pending(after uint64, limit int) []spool.Event {
	var out []spool.Event
	for _, ev := range q.events {
		if ev.Sequence <= after {
			continue
		}
		if len(out) >= limit {
			break
		}
		out = append(out, ev)
	}
	return out
}

func largeEventQueue(t *testing.T, count, payloadBytes int) *staticQueue {
	t.Helper()
	q := &staticQueue{}
	for i := 1; i <= count; i++ {
		raw, err := proto.Marshal(&agentv1.RuntimeEvent{
			EventId:           "evt-" + string(rune('a'+i-1)),
			NativeEventName:   "PreToolUse",
			NativePayloadJson: bytes.Repeat([]byte("x"), payloadBytes),
		})
		if err != nil {
			t.Fatalf("marshal event: %v", err)
		}
		q.events = append(q.events, spool.Event{Sequence: uint64(i), Data: raw})
	}
	return q
}

// A batch must respect the byte budget, not only the event count: the gRPC
// receive limit is measured in bytes, and oversized batches fail every retry.
func TestFlushBatchesByByteBudget(t *testing.T) {
	q := largeEventQueue(t, 10, 300*1024)
	c := &Client{spool: q}
	stream := &recordingStream{}

	sentThrough, more, err := c.flush(stream, 0)
	if err != nil {
		t.Fatalf("flush: %v", err)
	}
	if !more {
		t.Fatal("仍有未发送的事件，flush 应报告积压")
	}
	if len(stream.msgs) != 1 {
		t.Fatalf("一次 flush 应只发送一个批次，实际 %d", len(stream.msgs))
	}
	batch := stream.msgs[0].GetEvents()
	if batch == nil {
		t.Fatalf("消息不是事件批次: %+v", stream.msgs[0])
	}
	if got := proto.Size(batch); got > maxEventBatchBytes {
		t.Fatalf("批次大小 %d 超过预算 %d", got, maxEventBatchBytes)
	}
	if len(batch.Events) >= 10 {
		t.Fatalf("批次包含全部 %d 条事件，未受字节预算限制", len(batch.Events))
	}
	if sentThrough != uint64(len(batch.Events)) {
		t.Fatalf("sentThrough = %d，期望 %d", sentThrough, len(batch.Events))
	}
}

// Events smaller than the budget must still be sent together up to the count
// limit, so batching does not regress into one event per message.
func TestFlushKeepsBatchingSmallEvents(t *testing.T) {
	q := largeEventQueue(t, 5, 64)
	c := &Client{spool: q}
	stream := &recordingStream{}

	sentThrough, more, err := c.flush(stream, 0)
	if err != nil {
		t.Fatalf("flush: %v", err)
	}
	if more {
		t.Fatal("全部事件已发送，不应报告积压")
	}
	if len(stream.msgs) != 1 {
		t.Fatalf("应发送一个批次，实际 %d", len(stream.msgs))
	}
	if got := len(stream.msgs[0].GetEvents().Events); got != 5 {
		t.Fatalf("小事件批次条数 = %d，期望 5", got)
	}
	if sentThrough != 5 {
		t.Fatalf("sentThrough = %d，期望 5", sentThrough)
	}
}
