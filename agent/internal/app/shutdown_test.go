package app

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/spool"
	"github.com/UzJu/Axivow/agent/internal/transport"
)

// shutdownQueue 记录写入与关闭的先后顺序，验证 spool 不会在后台循环仍写时关闭。
type shutdownQueue struct {
	mu         sync.Mutex
	next       uint64
	closed     bool
	writeAfter bool
	order      []string
	stats      spool.Stats
}

func (q *shutdownQueue) AppendFunc(build func(uint64) []byte) (spool.Event, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		q.writeAfter = true
	}
	q.order = append(q.order, "write")
	q.next++
	seq := q.next
	return spool.Event{Sequence: seq, Data: build(seq)}, nil
}

func (q *shutdownQueue) Pending(after uint64, limit int) ([]spool.Event, error) { return nil, nil }

func (q *shutdownQueue) ReadBatch(after uint64, maxCount, maxBytes int) ([]spool.Event, uint64, error) {
	return nil, after, nil
}

func (q *shutdownQueue) Ack(uint64) error            { return nil }
func (q *shutdownQueue) Retire(uint64, string) error { return nil }
func (q *shutdownQueue) Depth() int                  { return 0 }
func (q *shutdownQueue) LastAcked() uint64           { return 0 }
func (q *shutdownQueue) NextSequence() uint64        { return q.next + 1 }
func (q *shutdownQueue) Dropped() int                { return 0 }
func (q *shutdownQueue) Stats() spool.Stats          { return q.stats }
func (q *shutdownQueue) Close() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.order = append(q.order, "closed")
	return nil
}

func (q *shutdownQueue) sawWriteAfterClose() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.writeAfter
}

func (q *shutdownQueue) lastOrder() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.order) == 0 {
		return ""
	}
	return q.order[len(q.order)-1]
}

// 取消 ctx 后，Run 返回（shutdownSequence.Close 返回）前后台循环必须停止，
// spool 只能在循环停止后关闭。
func TestShutdownSequenceCancelsWaitsThenCloses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	q := &shutdownQueue{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := transport.NewClient(logger, nil, q, "inst", "0.1.0", "darwin", "arm64")
	client.Start(ctx)

	var bg sync.WaitGroup
	bg.Add(1)
	loopReturned := make(chan struct{})
	go func() {
		defer bg.Done()
		defer close(loopReturned)
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}
			_, _ = q.AppendFunc(func(uint64) []byte { return []byte("event") })
			time.Sleep(time.Millisecond)
		}
	}()

	seq := &shutdownSequence{
		cancel:  cancel,
		loops:   &bg,
		client:  client,
		closers: []func(){func() { _ = q.Close() }},
	}
	seq.Close()

	select {
	case <-loopReturned:
	default:
		t.Fatal("shutdownSequence 返回时后台循环仍在运行")
	}
	if q.sawWriteAfterClose() {
		t.Fatal("spool 在后台循环仍写入时被关闭")
	}
	if got := q.lastOrder(); got != "closed" {
		t.Fatalf("关闭顺序末尾 = %q，期望 closed（closer 最后执行）", got)
	}
}

// shutdownSequence 必须真的取消 ctx 并等待 transport worker 退出。
func TestShutdownSequenceStopsTransportWorkers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	q := &shutdownQueue{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := transport.NewClient(logger, nil, q, "inst", "0.1.0", "darwin", "arm64")
	client.Start(ctx)

	done := make(chan struct{})
	go func() {
		(&shutdownSequence{cancel: cancel, client: client}).Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdownSequence 未在空闲 worker 上返回")
	}
	if ctx.Err() == nil {
		t.Fatal("shutdownSequence 未取消 daemon ctx")
	}
}
