package transport

import (
	"bytes"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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

func (q *staticQueue) AppendFunc(func(uint64) []byte) (spool.Event, error) {
	return spool.Event{}, nil
}
func (q *staticQueue) Ack(uint64) error            { return nil }
func (q *staticQueue) Depth() int                  { return len(q.events) }
func (q *staticQueue) LastAcked() uint64           { return 0 }
func (q *staticQueue) NextSequence() uint64        { return uint64(len(q.events)) }
func (q *staticQueue) Dropped() int                { return 0 }
func (q *staticQueue) Retire(uint64, string) error { return nil }
func (q *staticQueue) Stats() spool.Stats          { return spool.Stats{} }
func (q *staticQueue) Close() error                { return nil }

func (q *staticQueue) Pending(after uint64, limit int) ([]spool.Event, error) {
	events, _, err := q.ReadBatch(after, limit, 0)
	return events, err
}

func (q *staticQueue) ReadBatch(after uint64, maxCount, maxBytes int) ([]spool.Event, uint64, error) {
	var out []spool.Event
	next := after
	size := 0
	for _, ev := range q.events {
		if ev.Sequence <= after {
			continue
		}
		if maxCount > 0 && len(out) >= maxCount {
			break
		}
		// 首条无论多大必返回；之后按累计 Data 字节预算截止。
		if maxBytes > 0 && len(out) > 0 && size+len(ev.Data) > maxBytes {
			break
		}
		out = append(out, ev)
		size += len(ev.Data)
		next = ev.Sequence
	}
	return out, next, nil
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

// readBatchQueue 是 W1 最终契约下 flush/ACK 测试用的有界 fake：
//   - ReadBatch 按 maxCount/maxBytes 返回记录；
//   - Ack 对越界序号返回 spool.ErrAckOutOfRange 且不推进（用于验证 recvLoop 不中断）；
//   - AppendFunc 忽略返回值语义：设置了 appended 时只解析并投递覆盖事件，
//     否则按序号追加，模拟真实 spool 以便 Enqueue 后能被 flush 读到。
type readBatchQueue struct {
	mu       sync.Mutex
	events   []spool.Event
	nextSeq  uint64
	lastAck  uint64
	retired  []string
	acked    int
	stats    spool.Stats
	appended chan *agentv1.RuntimeEvent
}

func (q *readBatchQueue) AppendFunc(build func(uint64) []byte) (spool.Event, error) {
	q.mu.Lock()
	q.nextSeq++
	seq := q.nextSeq
	q.mu.Unlock()
	data := build(seq)
	ev := spool.Event{Sequence: seq, Data: data}
	if q.appended != nil {
		if data == nil {
			return ev, nil
		}
		var re agentv1.RuntimeEvent
		if err := proto.Unmarshal(data, &re); err == nil {
			select {
			case q.appended <- &re:
			default:
			}
		}
		return ev, nil
	}
	q.mu.Lock()
	q.events = append(q.events, ev)
	if seq >= q.nextSeq {
		q.nextSeq = seq
	}
	q.mu.Unlock()
	return ev, nil
}

func (q *readBatchQueue) Pending(after uint64, limit int) ([]spool.Event, error) {
	events, _, err := q.ReadBatch(after, limit, 0)
	return events, err
}

func (q *readBatchQueue) ReadBatch(after uint64, maxCount, maxBytes int) ([]spool.Event, uint64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []spool.Event
	next := after
	size := 0
	for _, ev := range q.events {
		if ev.Sequence <= after {
			continue
		}
		if maxCount > 0 && len(out) >= maxCount {
			break
		}
		if maxBytes > 0 && len(out) > 0 && size+len(ev.Data) > maxBytes {
			break
		}
		out = append(out, ev)
		size += len(ev.Data)
		next = ev.Sequence
	}
	return out, next, nil
}

func (q *readBatchQueue) Ack(through uint64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	end := q.nextSeq
	if len(q.events) > 0 && q.events[len(q.events)-1].Sequence > end {
		end = q.events[len(q.events)-1].Sequence
	}
	if through >= end+1 {
		return spool.ErrAckOutOfRange
	}
	q.acked++
	if through > q.lastAck {
		q.lastAck = through
	}
	return nil
}

func (q *readBatchQueue) Retire(seq uint64, reason string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.retired = append(q.retired, fmt.Sprintf("%d:%s", seq, reason))
	return nil
}

func (q *readBatchQueue) Depth() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	depth := 0
	for _, ev := range q.events {
		if ev.Sequence > q.lastAck {
			depth++
		}
	}
	return depth
}

func (q *readBatchQueue) LastAcked() uint64 { q.mu.Lock(); defer q.mu.Unlock(); return q.lastAck }
func (q *readBatchQueue) NextSequence() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.nextSeq + 1
}
func (q *readBatchQueue) Dropped() int { return 0 }
func (q *readBatchQueue) Stats() spool.Stats {
	q.mu.Lock()
	defer q.mu.Unlock()
	st := q.stats
	st.Depth = len(q.events)
	st.LastAcked = q.lastAck
	return st
}
func (q *readBatchQueue) Close() error { return nil }

// 一次 flush 只在 ReadBatch 的字节预算内发送一个批次，并报告仍有积压。
func TestFlushUsesReadBatchBudget(t *testing.T) {
	q := largeEventQueue(t, 10, 300*1024)
	c := &Client{spool: q}
	stream := &recordingStream{}

	next, more, err := c.flush(stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(stream.msgs) != 1 {
		t.Fatalf("一次 flush 应只发一个批次，实际 %d", len(stream.msgs))
	}
	if got := proto.Size(stream.msgs[0].GetEvents()); got > maxEventBatchBytes {
		t.Fatalf("批次 %d 字节超过预算 %d", got, maxEventBatchBytes)
	}
	if n := len(stream.msgs[0].GetEvents().Events); n >= 10 {
		t.Fatalf("批次包含全部 %d 条，未受预算限制", n)
	}
	if next == 0 || !more {
		t.Fatalf("next=%d more=%v，期望推进且仍有积压", next, more)
	}
	if c.lastSentEvents.Load() != next {
		t.Fatalf("lastSentEvents=%d，期望 %d", c.lastSentEvents.Load(), next)
	}
}

func TestFlushSendsSingleOversizedEvent(t *testing.T) {
	raw, err := proto.Marshal(&agentv1.RuntimeEvent{
		EventId: "huge", NativePayloadJson: bytes.Repeat([]byte("y"), maxEventBatchBytes+512*1024),
	})
	if err != nil {
		t.Fatal(err)
	}
	q := &staticQueue{events: []spool.Event{{Sequence: 1, Data: raw}}}
	c := &Client{spool: q}
	stream := &recordingStream{}
	next, more, err := c.flush(stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if next != 1 || len(stream.msgs) != 1 || len(stream.msgs[0].GetEvents().Events) != 1 {
		t.Fatalf("单条超预算事件必须独立发送，next=%d frames=%d", next, len(stream.msgs))
	}
	if !more {
		t.Fatal("超预算后仍有潜在积压，more 应为 true")
	}
}

func TestFlushRetiresCorruptRecordAndContinues(t *testing.T) {
	good, err := proto.Marshal(&agentv1.RuntimeEvent{EventId: "ok", Sequence: 2})
	if err != nil {
		t.Fatal(err)
	}
	q := &staticQueue{events: []spool.Event{
		{Sequence: 1, Data: []byte("bad-record")},
		{Sequence: 2, Data: good},
	}}
	bad := &retireRecordingQueue{staticQueue: q}
	c := &Client{spool: bad}
	stream := &recordingStream{}
	next, _, err := c.flush(stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(bad.retired) != 1 || bad.retired[0] != "1:unmarshal_failed" {
		t.Fatalf("Retire 调用 = %v，期望 [1:unmarshal_failed]", bad.retired)
	}
	if bad.acked != 0 {
		t.Fatalf("flush 直接调用了 Ack %d 次，必须只经 handleAck", bad.acked)
	}
	if next != 2 {
		t.Fatalf("next=%d，期望 2", next)
	}
	if got := len(stream.msgs[0].GetEvents().Events); got != 1 {
		t.Fatalf("批次条数 = %d，期望 1（损坏记录不发送）", got)
	}
}

// retireRecordingQueue 记录 Retire/Ack 调用，验证 flush 不直接推进 ACK 游标。
type retireRecordingQueue struct {
	*staticQueue
	mu      sync.Mutex
	retired []string
	acked   int
}

func (q *retireRecordingQueue) Retire(seq uint64, reason string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.retired = append(q.retired, fmt.Sprintf("%d:%s", seq, reason))
	return nil
}

func (q *retireRecordingQueue) Ack(uint64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.acked++
	return nil
}

func TestCorruptRetireReportedOncePerWindow(t *testing.T) {
	q := &readBatchQueue{events: []spool.Event{
		{Sequence: 1, Data: []byte("bad-1")},
		{Sequence: 2, Data: []byte("bad-2")},
		{Sequence: 3, Data: []byte("bad-3")},
	}}
	bad, err := proto.Marshal(&agentv1.RuntimeEvent{EventId: "ok", Sequence: 4})
	if err != nil {
		t.Fatal(err)
	}
	q.events = append(q.events, spool.Event{Sequence: 4, Data: bad})
	q.nextSeq = 4
	q.appended = make(chan *agentv1.RuntimeEvent, 8)
	c := &Client{spool: q}

	if _, _, err := c.flush(&recordingStream{}, 0); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-q.appended:
		if ev.GetNativeEventName() != "spool.skipped" {
			t.Fatalf("覆盖事件名 = %q", ev.GetNativeEventName())
		}
		if len(ev.GetFieldCoverage()) == 0 {
			t.Fatal("覆盖事件缺少 FieldCoverage")
		}
	case <-time.After(time.Second):
		t.Fatal("未上报覆盖缺口事件")
	}

	// 窗口内再回收一条：不得重复上报。
	q.mu.Lock()
	q.events = append(q.events, spool.Event{Sequence: 5, Data: []byte("bad-4")})
	q.nextSeq = 5
	q.mu.Unlock()
	if _, _, err := c.flush(&recordingStream{}, 4); err != nil {
		t.Fatal(err)
	}
	select {
	case <-q.appended:
		t.Fatal("同一限流窗口内重复上报覆盖事件")
	case <-time.After(50 * time.Millisecond):
	}
}

// TestFlushRetiresPoisonBatchAfterRepeatedSendFailures 断言服务端重复以非传输
// 错误拒绝同一批次首事件时，达到上限后回收该序号并写覆盖缺口，避免整流卡死。
func TestFlushRetiresPoisonBatchAfterRepeatedSendFailures(t *testing.T) {
	raw, err := proto.Marshal(&agentv1.RuntimeEvent{EventId: "poison", Sequence: 1})
	if err != nil {
		t.Fatal(err)
	}
	q := &readBatchQueue{events: []spool.Event{{Sequence: 1, Data: raw}}, nextSeq: 1}
	q.appended = make(chan *agentv1.RuntimeEvent, 8)
	c := &Client{spool: q}
	stream := &failingSendStream{err: status.Error(codes.ResourceExhausted, "message too large")}
	for i := 0; i < sendPoisonRetryLimit; i++ {
		if _, _, err := c.flush(stream, 0); err == nil {
			t.Fatalf("第 %d 次发送应返回错误", i+1)
		}
	}
	q.mu.Lock()
	retired := append([]string(nil), q.retired...)
	q.mu.Unlock()
	if len(retired) != 1 || retired[0] != "1:send_failed_after_retries" {
		t.Fatalf("retired=%v，期望毒批首序号被回收", retired)
	}
	select {
	case ev := <-q.appended:
		if ev.GetNativeEventName() != "spool.skipped" {
			t.Fatalf("覆盖事件名 = %q", ev.GetNativeEventName())
		}
	case <-time.After(time.Second):
		t.Fatal("毒批回收未上报覆盖缺口")
	}
}

// failingSendStream 总是返回指定的 Send 错误。
type failingSendStream struct {
	grpc.ClientStream
	err error
}

func (s *failingSendStream) Send(*agentv1.AgentMessage) error { return s.err }
func (s *failingSendStream) Recv() (*agentv1.BackendMessage, error) {
	return nil, io.EOF
}

// TestDroppedReadsSpoolStats 验证统计透传。
func TestDroppedReadsSpoolStats(t *testing.T) {
	q := &readBatchQueue{stats: spool.Stats{Dropped: 7}}
	c := &Client{spool: q}
	if got := c.Dropped(); got != 7 {
		t.Fatalf("Dropped() = %d，期望 7", got)
	}
}
