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
	// slowPathQueueDepth 限制每条连接排队等待持久化的消息数。Agent 新窗口
	// 通常只留 1-2 条在途，16 条足以吸收重连瞬间的突发。
	slowPathQueueDepth = 16
	// slowPathEnqueueWait 是队列满时允许阻塞收包循环的上限。超过后断流，
	// 让 Agent 重连重放；10 秒低于看门狗（60 秒）与离线阈值（90 秒）。
	slowPathEnqueueWait = 10 * time.Second
	// slowHandlerWarnThreshold 超过即记录 WARN，用于定位下一个慢处理点。
	slowHandlerWarnThreshold = 5 * time.Second
)

// streamJob 是慢路径上的一个处理单元，kind 只用于日志。
type streamJob struct {
	kind string
	run  func(context.Context) error
}

// slowPath 是每连接一个的串行 worker：事件与资产快照按入队顺序处理，
// 心跳等快消息不经过这里。worker 失败时关闭 failed，Connect 立即返回错误；
// EOF 时 wait 保证已入队任务处理完再结束流。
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
}

func newSlowPath(logger *slog.Logger, out *sendQueue, wait time.Duration) *slowPath {
	if wait <= 0 {
		wait = slowPathEnqueueWait
	}
	return &slowPath{
		logger:   logger,
		out:      out,
		jobs:     make(chan streamJob, slowPathQueueDepth),
		stopCh:   make(chan struct{}),
		failed:   make(chan struct{}),
		waitTime: wait,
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
				case <-p.jobs:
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
				err := job.run(ctx)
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

// enqueue 把消息交给 worker。队列满时最多等待 wait：超时断流而不是无限
// 拖住收包循环，保证心跳延迟有上界。
func (p *slowPath) enqueue(job streamJob) error {
	p.wg.Add(1)
	timer := time.NewTimer(p.waitTime)
	defer timer.Stop()
	select {
	case p.jobs <- job:
		return nil
	case <-p.failed:
		p.wg.Done()
		return p.err()
	case <-p.stopCh:
		p.wg.Done()
		return status.Error(codes.Unavailable, "Agent 慢路径已停止")
	case <-timer.C:
		p.wg.Done()
		p.logger.Warn("Agent 慢路径队列已满，断开控制流",
			"kind", job.kind, "depth", len(p.jobs))
		return status.Error(codes.ResourceExhausted, "Agent 慢路径队列已满")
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
