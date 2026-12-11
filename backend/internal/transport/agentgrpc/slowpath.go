package agentgrpc

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// slowPathQueueDepth 限制每个慢路径实例排队等待持久化的消息数（每连接
	// 每类）；事件与资产快照各一个实例，两条路径合计上限 2×。Agent 新窗口
	// 通常只留 1-2 条在途，16 条足以吸收重连瞬间的突发。
	slowPathQueueDepth = 16
	// slowPathEnqueueWait 是队列满时允许阻塞收包循环的上限。超过后断流，
	// 让 Agent 重连重放；10 秒低于看门狗（60 秒）与离线阈值（90 秒）。
	slowPathEnqueueWait = 10 * time.Second
	// slowHandlerWarnThreshold 超过即记录 WARN，用于定位下一个慢处理点。
	slowHandlerWarnThreshold = 5 * time.Second
	// slowPathJobTimeout 是单个慢路径任务的上限。心跳 ACK 会让 Agent 的看门狗
	// 保持安静，如果入库永久挂起且不返回错误，未确认窗口会一直占满；超时后
	// 按慢路径失败断流，Agent 重连后从 LastAcked 重放。该兜底依赖下游 store
	// 遵守 ctx 取消语义（事件入库与资产快照当前全链路透传 ctx）。
	slowPathJobTimeout = 3 * time.Minute
	// slowPathQueueBytes 是每个慢路径实例排队负载的字节上限（每连接每类）；
	// 事件与资产快照两条路径合计上限 2×。只按条数限流时，16 个接近 gRPC
	// 4 MiB 上限的资产快照可占约 64 MiB；按字节限流后排队内存有明确上界，
	// 单个超过上限的任务在队列为空时仍允许执行。
	slowPathQueueBytes int64 = 16 << 20
)

// streamJob 是慢路径上的一个处理单元，kind 只用于日志，bytes 是负载近似大小。
type streamJob struct {
	kind  string
	bytes int64
	run   func(context.Context) error
}

// slowPath 是每类慢任务一个的串行 worker：Connect 为事件与资产快照各建一个
// 实例，两类之间不保证顺序，同一实例内按入队顺序处理；心跳等快消息不经过这里。
// worker 失败时关闭 failed，Connect 立即返回错误；EOF 时 wait 保证已入队任务
// 处理完再结束流。
type slowPath struct {
	logger *slog.Logger
	out    *sendQueue
	jobs   chan streamJob
	stopCh chan struct{}
	failed chan struct{}

	stopOnce sync.Once
	failOnce sync.Once
	errMu    sync.Mutex
	errValue error
	wg       sync.WaitGroup
	waitTime time.Duration
	// jobTimeout 限制单个任务占用 worker 的时间；0 表示不限制（仅测试）。
	jobTimeout time.Duration
	// byteLimit 限制排队负载的近似字节数；0 表示不限制（仅测试）。
	byteLimit int64
	byteMu    sync.Mutex
	byteCount int64
	// spaceCh 在释放字节预算时发信号，唤醒等待空间的入队者。
	spaceCh chan struct{}
}

func newSlowPath(logger *slog.Logger, out *sendQueue, wait time.Duration) *slowPath {
	if wait <= 0 {
		wait = slowPathEnqueueWait
	}
	return &slowPath{
		logger:     logger,
		out:        out,
		jobs:       make(chan streamJob, slowPathQueueDepth),
		stopCh:     make(chan struct{}),
		failed:     make(chan struct{}),
		waitTime:   wait,
		jobTimeout: slowPathJobTimeout,
		byteLimit:  slowPathQueueBytes,
		spaceCh:    make(chan struct{}, 1),
	}
}

// start 启动 worker。ctx 必须绑定流生命周期：流结束时，正在执行的数据库
// 调用会随 ctx 取消而退出。
func (p *slowPath) start(ctx context.Context) {
	go func() {
		defer func() {
			// 未处理的任务也要归还 wg，避免 wait 永久阻塞。
			for {
				select {
				case job := <-p.jobs:
					p.releaseBytes(job.bytes)
					p.wg.Done()
				default:
					return
				}
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-p.stopCh:
				return
			case job := <-p.jobs:
				started := time.Now()
				jobCtx := ctx
				var cancel context.CancelFunc
				if p.jobTimeout > 0 {
					jobCtx, cancel = context.WithTimeout(ctx, p.jobTimeout)
				}
				err := job.run(jobCtx)
				p.releaseBytes(job.bytes)
				if cancel != nil {
					cancel()
				}
				if elapsed := time.Since(started); elapsed > slowHandlerWarnThreshold {
					p.logger.Warn("Agent 慢路径处理耗时过长",
						"kind", job.kind, "duration", elapsed)
				}
				if err != nil {
					// 先登记错误再归还 wg：EOF 的 wait 即使先看到 wg=0，
					// 也必须读到同一个错误。
					p.fail(fmt.Errorf("%s: %w", job.kind, err))
					p.wg.Done()
					return
				}
				p.wg.Done()
			}
		}
	}()
}

func (p *slowPath) fail(err error) {
	p.errMu.Lock()
	if p.errValue == nil {
		p.errValue = err
	}
	p.errMu.Unlock()
	p.out.Fail(err)
	p.failOnce.Do(func() { close(p.failed) })
}

func (p *slowPath) failedCh() <-chan struct{} { return p.failed }

func (p *slowPath) err() error {
	p.errMu.Lock()
	defer p.errMu.Unlock()
	return p.errValue
}

func (p *slowPath) stop() {
	p.stopOnce.Do(func() { close(p.stopCh) })
}

// reserveBytes 尝试为任务预留字节预算。队列为空时允许单个超过上限的任务，
// 避免超大快照被永久拒绝；其余情况必须满足 byteLimit。
func (p *slowPath) reserveBytes(n int64) bool {
	p.byteMu.Lock()
	defer p.byteMu.Unlock()
	if p.byteLimit <= 0 || p.byteCount == 0 || p.byteCount+n <= p.byteLimit {
		p.byteCount += n
		return true
	}
	return false
}

// releaseBytes 归还任务占用的字节预算，并唤醒等待空间的入队者。
func (p *slowPath) releaseBytes(n int64) {
	if n == 0 {
		return
	}
	p.byteMu.Lock()
	p.byteCount -= n
	p.byteMu.Unlock()
	select {
	case p.spaceCh <- struct{}{}:
	default:
	}
}

func (p *slowPath) queuedBytes() int64 {
	p.byteMu.Lock()
	defer p.byteMu.Unlock()
	return p.byteCount
}

// enqueue 把消息交给 worker。条数或字节预算满时最多等待 wait：超时断流而不是
// 无限拖住收包循环，保证心跳延迟有上界。
func (p *slowPath) enqueue(ctx context.Context, job streamJob) error {
	p.wg.Add(1)
	timer := time.NewTimer(p.waitTime)
	defer timer.Stop()

	for !p.reserveBytes(job.bytes) {
		select {
		case <-p.spaceCh:
			continue
		case <-ctx.Done():
			p.wg.Done()
			return ctx.Err()
		case <-p.failed:
			p.wg.Done()
			return p.err()
		case <-p.stopCh:
			p.wg.Done()
			return status.Error(codes.Unavailable, "Agent 慢路径已停止")
		case <-timer.C:
			p.wg.Done()
			p.logger.Warn("Agent 慢路径队列已满，断开控制流",
				"kind", job.kind, "depth", len(p.jobs),
				"queued_bytes", p.queuedBytes(), "job_bytes", job.bytes)
			return status.Error(codes.ResourceExhausted, "Agent 慢路径队列已满")
		}
	}
	select {
	case p.jobs <- job:
		return nil
	case <-ctx.Done():
		p.releaseBytes(job.bytes)
		p.wg.Done()
		return ctx.Err()
	case <-p.failed:
		p.releaseBytes(job.bytes)
		p.wg.Done()
		return p.err()
	case <-p.stopCh:
		p.releaseBytes(job.bytes)
		p.wg.Done()
		return status.Error(codes.Unavailable, "Agent 慢路径已停止")
	case <-timer.C:
		p.releaseBytes(job.bytes)
		p.wg.Done()
		p.logger.Warn("Agent 慢路径队列已满，断开控制流",
			"kind", job.kind, "depth", len(p.jobs),
			"queued_bytes", p.queuedBytes(), "job_bytes", job.bytes)
		return status.Error(codes.ResourceExhausted, "Agent 慢路径队列已满")
	}
}

// tryEnqueue 非阻塞地把任务交给 worker，供可重建的资产快照使用：
// 队列或字节预算满时返回 false，调用方丢弃本轮负载并继续收包，
// 绝不为快照结束控制流。
func (p *slowPath) tryEnqueue(job streamJob) bool {
	p.wg.Add(1)
	if !p.reserveBytes(job.bytes) {
		p.wg.Done()
		return false
	}
	select {
	case p.jobs <- job:
		return true
	case <-p.failed:
		p.releaseBytes(job.bytes)
		p.wg.Done()
		return false
	case <-p.stopCh:
		p.releaseBytes(job.bytes)
		p.wg.Done()
		return false
	default:
		p.releaseBytes(job.bytes)
		p.wg.Done()
		return false
	}
}

// wait 在流 EOF 时等待已入队任务处理完；worker 失败时立即返回该错误。
func (p *slowPath) wait(ctx context.Context) error {
	drained := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(drained)
	}()
	select {
	case <-drained:
		return p.err()
	case <-p.failed:
		return p.err()
	case <-ctx.Done():
		return ctx.Err()
	case <-p.stopCh:
		return nil
	}
}
