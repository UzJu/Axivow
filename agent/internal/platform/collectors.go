package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// 采集证据类别。
const (
	EvidenceKindProcess = "process"
	EvidenceKindSocket  = "socket"
	EvidenceKindFile    = "file"
	// EvidenceKindCoverage 表示不绑定单条观察的采集缺口（队列溢出、轮询模式、
	// 采样窗口内短命进程等）。
	EvidenceKindCoverage = "coverage"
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
// 或事件时间，统一为 UTC。OSUserID 是该证据可确定的 OS 用户身份；无法确定时
// 留空（消费方不得用 Agent 自身用户代替）。
type Evidence struct {
	Kind     string          `json:"kind"`
	Process  *Process        `json:"process,omitempty"`
	Socket   *Socket         `json:"socket,omitempty"`
	File     *FileEvent      `json:"file,omitempty"`
	Coverage *CoverageReport `json:"coverage,omitempty"`
	OSUserID string          `json:"os_user_id,omitempty"`
	// SocketImage is weak attribution from a recent process sample with the
	// same owning PID (and UID/SID when both sources report it).
	SocketImage string    `json:"socket_image,omitempty"`
	ObservedAt  time.Time `json:"observed_at"`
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
			OnCoverage: func(report CoverageReport) {
				collector.emitter.send(Evidence{
					Kind:       EvidenceKindCoverage,
					Coverage:   &report,
					ObservedAt: time.Now().UTC(),
				})
			},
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

	collector.processInterval = processInterval
	if processInterval > 0 {
		// 采样窗口内启动并退出的进程不可见；这是采样探针的固有缺口，启动时
		// 明确上报一次，避免被误读为“没有发生”。
		collector.emitCoverage("process", FieldCoverage{
			Path:   "process.short_lived",
			State:  CoverageNotCollected,
			Reason: fmt.Sprintf("进程采样间隔 %s：窗口内启动并退出的进程不可见", processInterval),
		})
		collector.wg.Add(1)
		go collector.processLoop(runCtx, probe, processInterval)
	}
	if socketInterval > 0 {
		collector.emitCoverage("socket", FieldCoverage{
			Path:   "socket.short_lived",
			State:  CoverageNotCollected,
			Reason: fmt.Sprintf("连接采样间隔 %s：窗口内建立并关闭的连接不可见", socketInterval),
		})
		collector.emitCoverage("socket", FieldCoverage{
			Path:   "socket.dns_sni",
			State:  CoverageNotCollected,
			Reason: "网络表只提供地址与状态，不采集 DNS 查询与 TLS SNI；未实现出口阻断",
		})
		collector.wg.Add(1)
		go collector.socketLoop(runCtx, probe, socketInterval)
	}
	return collector, nil
}

// emitCoverage 把不绑定单条观察的采集缺口投递到同一证据流。
func (c *collector) emitCoverage(subject string, fields ...FieldCoverage) {
	if len(fields) == 0 {
		return
	}
	c.emitter.send(Evidence{
		Kind:       EvidenceKindCoverage,
		Coverage:   &CoverageReport{Subject: subject, Fields: fields},
		ObservedAt: time.Now().UTC(),
	})
}

// optionInterval 解释采集间隔：0 取默认值，负数表示关闭。
func optionInterval(value, fallback time.Duration) time.Duration {
	if value == 0 {
		return fallback
	}
	return value
}

type processSample struct {
	at    time.Time
	byPID map[int]Process
}

type collector struct {
	cancel  context.CancelFunc
	emitter *boundedEmitter
	watcher Watcher
	wg      sync.WaitGroup

	// 上一轮快照用于集合 diff：只有新增或字段变化的进程/socket 才重新上报，
	// 避免每轮采样把同一份清单全量重发。
	prevProcesses    map[int]Process
	prevSockets      map[string]Socket
	prevSocketImages map[string]string
	processInterval  time.Duration
	processEvidence  atomic.Pointer[processSample]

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
		// 保留上一轮快照，下一轮成功时仍做差异比较，不整份重发。
		return
	}
	observedAt := time.Now().UTC()
	current := make(map[int]Process, len(processes))
	sample := &processSample{at: observedAt, byPID: make(map[int]Process, len(processes))}
	for _, process := range processes {
		if process.PID > 0 && process.Executable != "" {
			sample.byPID[process.PID] = Process{Executable: process.Executable, OSUserID: process.OSUserID}
		}
	}
	c.processEvidence.Store(sample)
	for index := range processes {
		process := processes[index]
		if previous, ok := c.prevProcesses[process.PID]; ok && sameProcess(previous, process) {
			current[process.PID] = process
			continue
		}
		evidence := process
		if c.emitter.send(Evidence{
			Kind:       EvidenceKindProcess,
			Process:    &evidence,
			OSUserID:   process.OSUserID,
			ObservedAt: observedAt,
		}) {
			current[process.PID] = process
		}
	}
	c.prevProcesses = current
}

// sameProcess 比较影响语义的进程字段。覆盖说明与启动时间也参与比较：受保护
// 进程从“字段缺失”恢复为“可读”时应重新上报。
func sameProcess(a, b Process) bool {
	if a.PID != b.PID || a.PPID != b.PPID || a.Name != b.Name ||
		a.Executable != b.Executable || a.OSUserID != b.OSUserID || a.Cmdline != b.Cmdline {
		return false
	}
	if (a.StartTime == nil) != (b.StartTime == nil) {
		return false
	}
	if a.StartTime != nil && !a.StartTime.Equal(*b.StartTime) {
		return false
	}
	return slices.Equal(a.Argv, b.Argv) && slices.Equal(a.Coverage, b.Coverage)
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
	current := make(map[string]Socket, len(sockets))
	images := make(map[string]string, len(sockets))
	sample := c.processEvidence.Load()
	if sample != nil && observedAt.Sub(sample.at) > 2*c.processInterval {
		sample = nil
	}
	for index := range sockets {
		socket := sockets[index]
		key := socketKey(socket)
		image := ""
		if sample != nil && socket.PID > 0 {
			owner := sample.byPID[socket.PID]
			if socket.OSUserID == "" || owner.OSUserID == "" || socket.OSUserID == owner.OSUserID {
				image = owner.Executable
			}
		}
		if previous, ok := c.prevSockets[key]; ok && sameSocket(previous, socket) && c.prevSocketImages[key] == image {
			current[key] = socket
			images[key] = image
			continue
		}
		evidence := socket
		if c.emitter.send(Evidence{
			Kind:        EvidenceKindSocket,
			Socket:      &evidence,
			SocketImage: image,
			OSUserID:    socket.OSUserID,
			ObservedAt:  observedAt,
		}) {
			current[key] = socket
			images[key] = image
		}
	}
	c.prevSockets = current
	c.prevSocketImages = images
}

// socketKey 标识一条连接的身份（不含状态），状态变化时仍复用同一 key 并触发
// 重新上报。
func socketKey(socket Socket) string {
	return fmt.Sprintf("%s|%s|%s|%d", socket.Protocol, socket.LocalAddr, socket.RemoteAddr, socket.PID)
}

func sameSocket(a, b Socket) bool {
	if a.State != b.State || a.OSUserID != b.OSUserID {
		return false
	}
	return slices.Equal(a.Coverage, b.Coverage)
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

func (e *boundedEmitter) send(evidence Evidence) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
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
