package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// 采集证据类别。
const (
	EvidenceKindProcess = "process"
	EvidenceKindSocket  = "socket"
	EvidenceKindFile    = "file"
)

// 默认采样间隔来自 Task 5 5.6 节：进程 5 秒、连接 15 秒、文件对账 30 秒。
// 这些是可调采样默认值，不构成低延迟审计保证。
const (
	DefaultProcessInterval = 5 * time.Second
	DefaultSocketInterval  = 15 * time.Second
	DefaultFileReconcile   = 30 * time.Second

	// defaultEvidenceBuffer 是 emit 队列容量。队列满时丢弃证据而不是阻塞采集，
	// 避免消费端变慢拖住进程/网络枚举循环。
	defaultEvidenceBuffer = 256
)

// CollectorOptions 控制采集编排的采样间隔与文件观察范围。
//
// 间隔为 0 时取对应默认值；为负数时关闭该类采集。Roots 为空时不启动文件观察。
// Exclude 与 DefaultExcludedPaths 合并，避免观察凭证与系统数据库路径。
// FileReconcile 作为 WatchOptions.Interval 传给平台实现：轮询实现按该间隔对账，
// 原生通知实现（如 inotify）忽略它。
type CollectorOptions struct {
	ProcessInterval time.Duration
	SocketInterval  time.Duration
	FileReconcile   time.Duration
	Roots           []string
	Exclude         []string
}

// Evidence 是一次采集得到的单条证据。Kind 决定哪个字段非空；ObservedAt 是采样
// 或事件时间，统一为 UTC。
type Evidence struct {
	Kind       string     `json:"kind"`
	Process    *Process   `json:"process,omitempty"`
	Socket     *Socket    `json:"socket,omitempty"`
	File       *FileEvent `json:"file,omitempty"`
	ObservedAt time.Time  `json:"observed_at"`
}

// StartCollectors 启动进程/socket 周期采样与文件观察，把结果交给 emit。
// 进程与 socket 在启动时立即采样一轮，之后按间隔采样。
//
// 调用方（app）只调用本函数一次，不自行启动后台 goroutine；所有循环与 watcher
// 生命周期由返回的 io.Closer 管理。Close 幂等，返回后不再调用 emit。
//
// emit 通过有界队列异步调用：消费端变慢时只丢弃证据（计入 dropped），不会阻塞
// 采集循环。进程/socket 枚举失败不会终止循环，也不伪造证据；文件 watcher 启动
// 失败会立即返回错误（例如所有根目录 permission_denied）。
func StartCollectors(ctx context.Context, probe Probe, opts CollectorOptions, emit func(Evidence)) (io.Closer, error) {
	if probe == nil {
		return nil, errors.New("collector: probe 不能为空")
	}
	if emit == nil {
		return nil, errors.New("collector: emit 不能为空")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	processInterval := optionInterval(opts.ProcessInterval, DefaultProcessInterval)
	socketInterval := optionInterval(opts.SocketInterval, DefaultSocketInterval)
	fileInterval := optionInterval(opts.FileReconcile, DefaultFileReconcile)

	runCtx, cancel := context.WithCancel(ctx)
	collector := &collector{
		cancel:  cancel,
		emitter: newBoundedEmitter(emit, defaultEvidenceBuffer),
	}

	// 先启动文件观察，失败时不留下任何 goroutine。
	if len(opts.Roots) > 0 && fileInterval > 0 {
		watcher, err := probe.WatchFiles(runCtx, WatchOptions{
			Roots:    opts.Roots,
			Exclude:  opts.Exclude,
			Interval: fileInterval,
		}, func(event FileEvent) {
			if event.ObservedAt.IsZero() {
				event.ObservedAt = time.Now().UTC()
			}
			collector.emitter.send(Evidence{
				Kind:       EvidenceKindFile,
				File:       &event,
				ObservedAt: event.ObservedAt,
			})
		})
		if err != nil {
			cancel()
			collector.emitter.close()
			return nil, fmt.Errorf("collector: 启动文件观察失败: %w", err)
		}
		collector.watcher = watcher
	}

	if processInterval > 0 {
		collector.wg.Add(1)
		go collector.processLoop(runCtx, probe, processInterval)
	}
	if socketInterval > 0 {
		collector.wg.Add(1)
		go collector.socketLoop(runCtx, probe, socketInterval)
	}
	return collector, nil
}

// optionInterval 解释采集间隔：0 取默认值，负数表示关闭。
func optionInterval(value, fallback time.Duration) time.Duration {
	if value == 0 {
		return fallback
	}
	return value
}

type collector struct {
	cancel  context.CancelFunc
	emitter *boundedEmitter
	watcher Watcher
	wg      sync.WaitGroup

	closeOnce sync.Once
	closeErr  error
}

// Close 停止所有采集循环与 watcher，并等待 emit 队列排空。可安全重复调用。
func (c *collector) Close() error {
	c.closeOnce.Do(func() {
		c.cancel()
		if c.watcher != nil {
			c.closeErr = c.watcher.Close()
		}
		c.wg.Wait()
		// watcher 已停止，此后不会再有新证据入队。
		c.emitter.close()
	})
	return c.closeErr
}

// Dropped 返回因 emit 队列满而丢弃的证据数量。
func (c *collector) Dropped() uint64 {
	return c.emitter.dropped.Load()
}

func (c *collector) processLoop(ctx context.Context, probe Probe, interval time.Duration) {
	defer c.wg.Done()
	c.collectProcesses(ctx, probe)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.collectProcesses(ctx, probe)
		}
	}
}

func (c *collector) collectProcesses(ctx context.Context, probe Probe) {
	processes, err := probe.EnumerateProcesses(ctx)
	if err != nil {
		// 单轮失败不终止循环，也不补造证据；能力状态由 Capabilities 声明。
		return
	}
	observedAt := time.Now().UTC()
	for index := range processes {
		process := processes[index]
		c.emitter.send(Evidence{
			Kind:       EvidenceKindProcess,
			Process:    &process,
			ObservedAt: observedAt,
		})
	}
}

func (c *collector) socketLoop(ctx context.Context, probe Probe, interval time.Duration) {
	defer c.wg.Done()
	c.collectSockets(ctx, probe)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.collectSockets(ctx, probe)
		}
	}
}

func (c *collector) collectSockets(ctx context.Context, probe Probe) {
	sockets, err := probe.ListSockets(ctx)
	if err != nil {
		return
	}
	observedAt := time.Now().UTC()
	for index := range sockets {
		socket := sockets[index]
		c.emitter.send(Evidence{
			Kind:       EvidenceKindSocket,
			Socket:     &socket,
			ObservedAt: observedAt,
		})
	}
}

// boundedEmitter 用有界队列隔离 emit 消费端与采集循环。send 永不阻塞；
// 队列满时丢弃并计数。close 之后继续 send 也只会丢弃，不会向已关闭 channel
// 发送（用于防御不遵守 Watcher 关闭契约的实现）。
type boundedEmitter struct {
	emit    func(Evidence)
	queue   chan Evidence
	done    chan struct{}
	once    sync.Once
	mu      sync.Mutex
	closed  bool
	dropped atomic.Uint64
}

func newBoundedEmitter(emit func(Evidence), size int) *boundedEmitter {
	if size <= 0 {
		size = defaultEvidenceBuffer
	}
	emitter := &boundedEmitter{
		emit:  emit,
		queue: make(chan Evidence, size),
		done:  make(chan struct{}),
	}
	go emitter.loop()
	return emitter
}

func (e *boundedEmitter) send(evidence Evidence) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		e.dropped.Add(1)
		return
	}
	select {
	case e.queue <- evidence:
	default:
		e.dropped.Add(1)
	}
}

func (e *boundedEmitter) close() {
	e.once.Do(func() {
		e.mu.Lock()
		e.closed = true
		close(e.queue)
		e.mu.Unlock()
		<-e.done
	})
}

func (e *boundedEmitter) loop() {
	defer close(e.done)
	for evidence := range e.queue {
		e.emit(evidence)
	}
}
