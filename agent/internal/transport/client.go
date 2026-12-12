// Package transport 实现 Agent 到 Backend 的 gRPC 控制流客户端。
package transport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// Callbacks let the daemon react to platform messages.
type Callbacks struct {
	// OnPolicy receives a platform policy snapshot for verification and
	// application. The handler must verify the signature before use. It runs on
	// the policy worker, never on the receive loop, and its ctx bounds the work.
	OnPolicy func(ctx context.Context, version string, expiresAtUnixNano int64, policyYAML, signature []byte) error
	// OnCommand returns the result the agent reports for a control command. It
	// runs serially on the command worker.
	OnCommand func(cmd *agentv1.ControlCommand) *agentv1.ActionResult
	// OnUpgradeOffer applies an offered release and returns the reported result.
	// It runs single-flight on the upgrade worker; ctx carries the offer budget.
	OnUpgradeOffer func(ctx context.Context, offer *agentv1.UpgradeOffer) *agentv1.UpgradeResult
	// OnConnect runs after a new stream is established. Asset snapshots are
	// queued in memory, so a snapshot enqueued on a stream that dies before it
	// is sent would otherwise be lost until the next discovery interval. The
	// daemon resends its cached snapshots here; it must not block.
	OnConnect func()
	// OnReady runs after the first response from the backend on a stream.
	OnReady func()
}

// Client is the Agent 控制流客户端：把 spool 中的事件经 Connect 流上报，并按 ACK 清理。
//
// 结构不变量：
//   - 任一时刻只有一个 goroutine 调用 stream.Send（sendLoop；建流引导代码在启动
//     goroutine 之前发送，仍是单线程）。
//   - recvLoop 只做 ACK 与投递，策略/命令/升级在各自的有界 worker 中执行。
//   - 每条流的 outbox/wake 在 Run 返回前清空，重连不串流。
type Client struct {
	logger       *slog.Logger
	conn         grpc.ClientConnInterface
	agentVersion string
	os           string
	arch         string
	spool        spool.Queue
	callbacks    Callbacks

	wake   chan struct{}
	outbox chan *agentv1.AgentMessage

	// 三类投递队列由 recvLoop 写入、专用 worker 消费；容量与合并语义见
	// receiver.go。
	policyQ  chan *agentv1.PolicySnapshot
	commandQ chan *agentv1.ControlCommand
	upgradeQ chan *agentv1.UpgradeOffer

	commandMu       sync.Mutex
	commandInflight map[string]struct{}

	startOnce    sync.Once
	workerMu     sync.Mutex
	workerCtx    context.Context
	workerCancel context.CancelFunc
	// workers tracks the policy/command/upgrade goroutines so Stop can wait for
	// an in-flight command (kill/uninstall) before the daemon closes resources.
	workers sync.WaitGroup

	// newStream 是测试缝：默认 nil 时使用 c.conn。
	newStream func(ctx context.Context) (agentv1.AgentControlService_ConnectClient, error)

	// lastEnqueueWarn 用于对入队失败日志限频（每 30s 最多一条）。
	lastEnqueueWarn atomic.Int64

	// lastRecvUnix / lastSentEvents 供停滞看门狗判断“已发未 ACK 且长时间无入站帧”。
	lastRecvUnix   atomic.Int64
	lastSentEvents atomic.Uint64
	// sentCount 统计进程启动后真正写入控制流的事件数，供健康快照使用。
	sentCount atomic.Uint64

	// inflightMu 保护已发但未 ACK 的批次窗口（见 inflight.go），把重连后的
	// 洪泛限制为有界流水线。
	inflightMu    sync.Mutex
	inflight      []inflightBatch
	inflightBytes int64

	streamGen atomic.Uint64

	// upgradeBusy 标记升级 worker 正在执行：单飞语义不能只靠队列容量，
	// worker 取出 offer 后队列为空，新 offer 仍必须被拒绝。
	upgradeBusy atomic.Bool

	stats counters

	skipMu    sync.Mutex
	skipStats skipStats

	// ackMu 保护已发送但未确认的事件映射；safeAckCursor 用它计算“遇到第一个
	// rejected/缺失序号即停止”的安全游标，而不是直接信任 max-seq。
	ackMu          sync.Mutex
	ackPending     map[uint64]string
	ackBlockedSeq  uint64
	ackMissingCnt  int
	ackGapMu       sync.Mutex
	ackGap         ackGapStats
	sendMu         sync.Mutex
	sendBlockSeq   uint64
	sendBlockCount int

	// stateMu guards fields mirrored into every heartbeat and resent on each
	// reconnect: installation id, capabilities, cached policy version and
	// self-check status.
	stateMu        sync.RWMutex
	installationID string
	capabilities   []*agentv1.AgentCapability
	policyVersion  string
	status         string
	heartbeat      time.Duration
}

func NewClient(logger *slog.Logger, conn grpc.ClientConnInterface, sp spool.Queue, installationID, agentVersion, osName, arch string) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	workerCtx, workerCancel := context.WithCancel(context.Background())
	return &Client{
		logger:          logger,
		conn:            conn,
		spool:           sp,
		installationID:  installationID,
		agentVersion:    agentVersion,
		os:              osName,
		arch:            arch,
		wake:            make(chan struct{}, 1),
		outbox:          make(chan *agentv1.AgentMessage, outboxCapacity),
		policyQ:         make(chan *agentv1.PolicySnapshot, policyQueueCap),
		commandQ:        make(chan *agentv1.ControlCommand, commandQueueCap),
		upgradeQ:        make(chan *agentv1.UpgradeOffer, upgradeQueueCap),
		commandInflight: map[string]struct{}{},
		workerCtx:       workerCtx,
		workerCancel:    workerCancel,
		heartbeat:       30 * time.Second,
	}
}

// Start launches the policy/command/upgrade workers exactly once. Their
// lifetime is bound to the daemon ctx, not to a stream: a disconnect must not
// abort an in-flight kill/uninstall, and the result frame stays queued in the
// outbox until a later stream delivers it.
func (c *Client) Start(ctx context.Context) {
	c.startOnce.Do(func() {
		c.workerMu.Lock()
		if c.workerCancel != nil {
			c.workerCancel()
		}
		c.workerCtx, c.workerCancel = context.WithCancel(ctx)
		workerCtx := c.workerCtx
		c.workers.Add(3)
		c.workerMu.Unlock()
		go func() { defer c.workers.Done(); c.policyWorker(workerCtx) }()
		go func() { defer c.workers.Done(); c.commandWorker(workerCtx) }()
		go func() { defer c.workers.Done(); c.upgradeWorker(workerCtx) }()
	})
}

// Stop cancels the worker context and waits for the policy/command/upgrade
// goroutines to exit. It must be called before the local spool or connection is
// closed: a command already accepted by the worker keeps executing (kill and
// uninstall are not cancellable OS operations) and only returns afterwards, so
// Run must not report completion while a side effect is still in flight.
// Start must have been called before Stop.
func (c *Client) Stop() {
	c.workerMu.Lock()
	if c.workerCancel != nil {
		c.workerCancel()
	}
	c.workerMu.Unlock()
	c.workers.Wait()
}

// workerContext returns the worker lifetime ctx, never nil.
func (c *Client) workerContext() context.Context {
	c.workerMu.Lock()
	defer c.workerMu.Unlock()
	if c.workerCtx == nil {
		return context.Background()
	}
	return c.workerCtx
}

func (c *Client) openStream(ctx context.Context) (agentv1.AgentControlService_ConnectClient, error) {
	if c.newStream != nil {
		return c.newStream(ctx)
	}
	return agentv1.NewAgentControlServiceClient(c.conn).Connect(ctx)
}

// SetCallbacks installs policy/command handlers before Run.
func (c *Client) SetCallbacks(cb Callbacks) { c.callbacks = cb }

// SetHeartbeatInterval overrides the default 30s heartbeat cadence.
func (c *Client) SetHeartbeatInterval(d time.Duration) {
	if d <= 0 {
		return
	}
	c.stateMu.Lock()
	c.heartbeat = d
	c.stateMu.Unlock()
}

// SetCapabilities stores the capability report that is resent on every
// (re)connect so the Control Plane never works from a stale snapshot.
func (c *Client) SetCapabilities(caps []*agentv1.AgentCapability) {
	c.stateMu.Lock()
	c.capabilities = caps
	c.stateMu.Unlock()
}

// SetInstallationID hot-updates the installation id used in AgentHello, so a
// re-enrollment is picked up without restarting the daemon.
func (c *Client) SetInstallationID(id string) {
	c.stateMu.Lock()
	c.installationID = id
	c.stateMu.Unlock()
}

func (c *Client) currentInstallationID() string {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.installationID
}

// SetPolicyVersion records the cached and applied policy version for heartbeats.
func (c *Client) SetPolicyVersion(version string) {
	c.stateMu.Lock()
	c.policyVersion = version
	c.stateMu.Unlock()
}

// SetStatus records the Agent self-check status for heartbeats.
func (c *Client) SetStatus(status string) {
	c.stateMu.Lock()
	c.status = status
	c.stateMu.Unlock()
}

func (c *Client) snapshotState() (caps []*agentv1.AgentCapability, policyVersion, status string, heartbeat time.Duration) {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.capabilities, c.policyVersion, c.status, c.heartbeat
}

func (c *Client) log() *slog.Logger {
	if c.logger != nil {
		return c.logger
	}
	return slog.Default()
}

// Dropped returns the number of events evicted because the local queue was
// full; the daemon reports this as a coverage gap.
func (c *Client) Dropped() int { return int(c.spool.Stats().Dropped) }

// QueueStats 返回本地队列的完整快照，供覆盖缺口分类上报。
func (c *Client) QueueStats() spool.Stats { return c.spool.Stats() }

// SentCount reports how many events were written to the control stream since
// process start. It feeds the axivow.agent_health/v1 snapshot.
func (c *Client) SentCount() uint64 { return c.sentCount.Load() }

// WorkerStats 是控制流 worker 的计数器快照。
type WorkerStats struct {
	CommandDeduped  uint64
	CommandDropped  uint64
	CommandSlow     uint64
	UpgradeRejected uint64
	UpgradeDeduped  uint64
	OutboxDropped   uint64
	ControlDropped  uint64
	Skipped         uint64
}

// Stats reports control-flow worker counters.
func (c *Client) Stats() WorkerStats {
	c.skipMu.Lock()
	skipped := c.skipStats.Total
	c.skipMu.Unlock()
	return WorkerStats{
		CommandDeduped:  c.stats.commandDeduped.Load(),
		CommandDropped:  c.stats.commandDropped.Load(),
		CommandSlow:     c.stats.commandSlow.Load(),
		UpgradeRejected: c.stats.upgradeRejected.Load(),
		UpgradeDeduped:  c.stats.upgradeDeduped.Load(),
		OutboxDropped:   c.stats.outboxDropped.Load(),
		ControlDropped:  c.stats.controlDropped.Load(),
		Skipped:         skipped,
	}
}

// Judge sends one bounded synchronous adjudication request over the existing
// authenticated connection. It does not use the event stream, so a slow model
// cannot block event ACKs.
func (c *Client) Judge(ctx context.Context, req *agentv1.JudgeRuntimeEventRequest) (*agentv1.JudgeRuntimeEventResponse, error) {
	client := agentv1.NewAgentControlServiceClient(c.conn)
	return client.JudgeRuntimeEvent(ctx, req)
}

// Run 打开一条 Connect 流并运行收发循环，直到该流结束或 ctx 取消。
//
// 每条流有独立的发送状态；返回前必须让 recvLoop 与 sendLoop 都退出
// （cancel + CloseSend + WaitGroup），否则旧 sendLoop 会与新流共享
// wake/outbox，吞掉新一代连接的唤醒信号。
func (c *Client) Run(ctx context.Context) error {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	stream, err := c.openStream(sctx)
	if err != nil {
		return err
	}

	// 不变量：易失帧绝不跨流。上一代遗留的快照/能力/报告在建立新流后重新
	// 生成（能力由 Hello 后的镜像重发，快照由 OnConnect 重新入队）。
	c.drainWake()
	if n := c.purgeVolatileOutbox(); n > 0 {
		c.log().Info("重连时丢弃上一代连接的易失帧", "frames", n)
	}

	// 上一代流的未确认批次永远不会再被 ACK，必须在新流开始时丢弃窗口，
	// 否则首次 flush 会被旧窗口挡住。
	c.resetInflight()

	sr := &streamRun{stream: stream, gen: c.streamGen.Add(1)}
	// 新流建立即刷新接收时间，让看门狗从本流开始计时，而不是上一流的旧值。
	c.noteRecv()

	hello := &agentv1.AgentHello{
		InstallationId:    c.currentInstallationID(),
		AgentVersion:      c.agentVersion,
		Os:                c.os,
		Architecture:      c.arch,
		ProtocolVersion:   "v1",
		LastAckedSequence: c.spool.LastAcked(),
	}
	// 建流引导代码在启动 goroutine 之前发送，仍是单线程。
	if err := sr.send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: hello}}); err != nil {
		_ = stream.CloseSend()
		return err
	}
	// Resend the capability report and any events buffered before this
	// connection; otherwise a reconnect would wait for the next wake signal.
	if caps, _, _, _ := c.snapshotState(); len(caps) > 0 {
		if err := sr.send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Capabilities{
			Capabilities: &agentv1.CapabilityReport{Capabilities: caps},
		}}); err != nil {
			_ = stream.CloseSend()
			return err
		}
	}
	// Cached asset snapshots are resent on every new stream: the send queue is
	// in-memory, so a snapshot consumed by a stream that failed mid-send would
	// otherwise be lost until the next discovery interval.
	if c.callbacks.OnConnect != nil {
		c.callbacks.OnConnect()
	}
	// sentThrough tracks what this connection already transmitted so a wake
	// signal does not resend events the backend has not ACKed yet. A new
	// connection starts from lastAcked, replaying anything unconfirmed.
	// Establish liveness before replaying queued observations and events.
	if err := c.sendHeartbeat(sr); err != nil {
		return err
	}
	sentThrough, more, err := c.flush(stream, c.spool.LastAcked())
	if err != nil {
		_ = stream.CloseSend()
		return err
	}
	if more {
		// 重放超过一个批次时，让 sendLoop 继续排空而不是等下一条新事件。
		c.signal()
	}

	errCh := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); errCh <- c.recvLoop(sctx, sr) }()
	go func() { defer wg.Done(); errCh <- c.sendLoop(sctx, sr, sentThrough) }()

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errCh:
	}
	// 关键不变量：取消该流上下文 → 阻塞中的 Send/Recv 返回 → 两个循环都退出，
	// 之后才允许建立下一条流，杜绝旧 sendLoop 与新流共享 wake/outbox。
	// CloseSend 必须在两个循环退出后调用：它与并发 Send 共享流状态，提前调用
	// 会被 -race 判为数据竞争。
	cancel()
	wg.Wait()
	_ = stream.CloseSend()

	if ctx.Err() != nil {
		return nil
	}
	if errors.Is(runErr, io.EOF) {
		return nil
	}
	return runErr
}
