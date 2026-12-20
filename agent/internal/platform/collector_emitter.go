package platform

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// defaultBatchWait 限制进程/连接快照单轮投递为等待消费端排空可花费的总时间。
// 瞬时大批量快照可在该预算内分批入队；持续过载时整轮最多等待这么久，避免慢消费端
// 拖住采集循环。文件 watcher 通知不走此路径，始终保持非阻塞。
const defaultBatchWait = 250 * time.Millisecond

// boundedEmitter 用有界队列隔离 emit 消费端与采集循环。send 永不阻塞；
// 队列满时丢弃并计数。sendBatch 在整轮时间预算内等待队列空位，供进程/连接快照
// 批量投递使用。close 之后继续 send/sendBatch 也只会丢弃，不会向已关闭 channel
// 发送（用于防御不遵守 Watcher 关闭契约的实现）。
type boundedEmitter struct {
	emit    func(Evidence)
	queue   chan Evidence
	done    chan struct{}
	closing chan struct{}
	once    sync.Once
	mu      sync.RWMutex
	closed  bool
	dropped atomic.Uint64
}

func newBoundedEmitter(emit func(Evidence), size int) *boundedEmitter {
	if size <= 0 {
		size = defaultEvidenceBuffer
	}
	emitter := &boundedEmitter{
		emit:    emit,
		queue:   make(chan Evidence, size),
		done:    make(chan struct{}),
		closing: make(chan struct{}),
	}
	go emitter.loop()
	return emitter
}

// send 非阻塞投递单条证据，用于文件通知与覆盖缺口。
func (e *boundedEmitter) send(evidence Evidence) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		e.dropped.Add(1)
		return false
	}
	select {
	case e.queue <- evidence:
		return true
	default:
		e.dropped.Add(1)
		return false
	}
}

// sendWait 尝试投递单条证据；队列满时等待空位、ctx 结束或 close。
// 调用方负责保证 ctx 带截止时间或有其他有界退出条件。
func (e *boundedEmitter) sendWait(ctx context.Context, evidence Evidence) bool {
	e.mu.RLock()
	if e.closed {
		e.dropped.Add(1)
		e.mu.RUnlock()
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		e.dropped.Add(1)
		e.mu.RUnlock()
		return false
	}
	select {
	case e.queue <- evidence:
		e.mu.RUnlock()
		return true
	default:
	}
	select {
	case e.queue <- evidence:
		e.mu.RUnlock()
		return true
	case <-e.closing:
		e.dropped.Add(1)
		e.mu.RUnlock()
		return false
	case <-ctx.Done():
		e.dropped.Add(1)
		e.mu.RUnlock()
		return false
	}
}

// sendBatch 在整轮时间预算内按顺序投递一批证据。返回的切片与 items 对齐，
// 标记每条是否成功入队；因预算耗尽、ctx 取消或 close 而未尝试的剩余条目同样
// 计入 dropped。调用方只应把成功条目记入当前快照，使被丢弃项在下一轮重试。
func (e *boundedEmitter) sendBatch(ctx context.Context, items []Evidence, budget time.Duration) []bool {
	if len(items) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if budget <= 0 {
		budget = defaultBatchWait
	}
	batchCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	sent := make([]bool, len(items))
	for index := range items {
		if !e.sendWait(batchCtx, items[index]) {
			if remaining := len(items) - index - 1; remaining > 0 {
				e.dropped.Add(uint64(remaining))
			}
			return sent
		}
		sent[index] = true
	}
	return sent
}

func (e *boundedEmitter) close() {
	e.once.Do(func() {
		if e.closing != nil {
			close(e.closing)
		}
		e.mu.Lock()
		e.closed = true
		close(e.queue)
		e.mu.Unlock()
		if e.done != nil {
			<-e.done
		}
	})
}

func (e *boundedEmitter) loop() {
	defer close(e.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var reported uint64
	report := func() {
		n := e.dropped.Load()
		if n == reported {
			return
		}
		e.emit(Evidence{Kind: EvidenceKindCoverage, ObservedAt: time.Now().UTC(),
			Coverage: &CoverageReport{Subject: "collector", Fields: []FieldCoverage{{
				Path: "collector.dropped", State: CoverageNotCollected,
				Reason: fmt.Sprintf("采集队列过载：本次丢弃 %d 条证据，累计 %d 条；进程和连接将在后续采样重试", n-reported, n),
			}}}})
		reported = n
	}
	for {
		select {
		case evidence, ok := <-e.queue:
			if !ok {
				report()
				return
			}
			e.emit(evidence)
		case <-ticker.C:
			report()
		}
	}
}
