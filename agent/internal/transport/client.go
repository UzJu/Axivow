// Package transport 实现 Agent 到 Backend 的 gRPC 控制流客户端。
package transport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/proto"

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

// Enqueue 把事件放入本地 spool 并唤醒发送。序号由 spool 分配并写入事件，
// 保证后端 ACK 的连续序号能推进 spool。入队失败（序列化/磁盘）已由 spool
// 消耗序号并计入覆盖缺口；这里只做限频日志。
func (c *Client) Enqueue(event *agentv1.RuntimeEvent) error {
	if event == nil {
		return nil
	}
	_, err := c.spool.AppendFunc(func(seq uint64) []byte {
		event.Sequence = seq
		data, err := proto.Marshal(event)
		if err != nil {
			c.logger.Warn("序列化事件失败", "error", err)
			return nil
		}
		return data
	})
	if err != nil {
		c.warnEnqueueFailed(err)
	}
	c.signal()
	return err
}

// SendCapabilities queues a capability report for the current stream. The
// frame is volatile: a reconnect drops a stale copy and re-mirrors the stored
// capabilities after Hello instead.
func (c *Client) SendCapabilities(caps []*agentv1.AgentCapability) {
	c.enqueueVolatile(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Capabilities{Capabilities: &agentv1.CapabilityReport{Capabilities: caps}}}, "能力报告")
}

// SendAssetSnapshot queues an asset snapshot for the current stream.
func (c *Client) SendAssetSnapshot(snap *agentv1.AssetSnapshot) {
	c.enqueueVolatile(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_AssetSnapshot{AssetSnapshot: snap}}, "资产快照")
}

// SendActionResult queues a control-action result. Uninstall reports a second
// result after purge, and that frame must survive a reconnect.
func (c *Client) SendActionResult(res *agentv1.ActionResult) error {
	if c == nil || res == nil {
		return nil
	}
	return c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_ActionResult{ActionResult: res}})
}

// WaitOutboxDrained returns when the control outbox is empty or ctx ends.
// A frame already taken by the sender may still be inside Send.
func (c *Client) WaitOutboxDrained(ctx context.Context) error {
	if c == nil {
		return nil
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if len(c.outbox) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// SendUpgradeResult queues an upgrade result frame. It is used for the
// post-restart confirmation produced by Installer.ConsumePending and must not
// be dropped: the result frame survives a reconnect (at-least-once).
func (c *Client) SendUpgradeResult(res *agentv1.UpgradeResult) {
	if res == nil {
		return
	}
	if err := c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: res}}); err != nil {
		c.log().Warn("发送升级结果失败，结果帧已丢失", "error", err)
	}
}

// SendEgressReport queues one model-endpoint egress state report. Reports are
// bounded by the builder; a full outbox drops the frame rather than blocking
// the control loop.
func (c *Client) SendEgressReport(report *agentv1.EgressReport) {
	if report == nil {
		return
	}
	c.enqueueVolatile(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_EgressReport{EgressReport: report}}, "入口/出口状态报告")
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

func (c *Client) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// Judge sends one bounded synchronous adjudication request over the existing
// authenticated connection. It does not use the event stream, so a slow model
// cannot block event ACKs.
func (c *Client) Judge(ctx context.Context, req *agentv1.JudgeRuntimeEventRequest) (*agentv1.JudgeRuntimeEventResponse, error) {
	client := agentv1.NewAgentControlServiceClient(c.conn)
	return client.JudgeRuntimeEvent(ctx, req)
}

// AuthorizeRuntimeAction sends one synchronous pre-execution authorization
// request over the existing authenticated connection. It is separate from
// event ingestion so an unavailable backend cannot block event ACKs; callers
// apply their own failure mode when the RPC fails.
func (c *Client) AuthorizeRuntimeAction(ctx context.Context, req *agentv1.AuthorizeRuntimeActionRequest) (*agentv1.AuthorizeRuntimeActionResponse, error) {
	client := agentv1.NewAgentControlServiceClient(c.conn)
	return client.AuthorizeRuntimeAction(ctx, req)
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

// 一个事件批次的边界。字节上限决定成败：gRPC 服务端按字节拒绝超限消息，
// 而被拒绝的批次永远不会被 ACK，会随重连无限重发。
const (
	maxEventBatchCount = 500
	maxEventBatchBytes = 1 << 20
)

// flush sends pending events newer than after using ReadBatch's byte budget and
// returns the spool cursor (last sequence read or retired). more reports that
// records remain, so the caller can drain the spool without waiting for a new
// event to arrive.
func (c *Client) flush(stream agentv1.AgentControlService_ConnectClient, after uint64) (uint64, bool, error) {
	if lastAcked := c.spool.LastAcked(); lastAcked > after {
		after = lastAcked
	}
	batch := &agentv1.RuntimeEventBatch{}
	cursor := after
	budget := maxEventBatchBytes
	retired := 0
	more := false
	sentMax := after
	for len(batch.Events) < maxEventBatchCount {
		requested := maxEventBatchCount - len(batch.Events)
		events, nextAfter, err := c.spool.ReadBatch(cursor, requested, budget)
		if err != nil {
			return cursor, false, err
		}
		if len(events) == 0 {
			cursor = nextAfter
			break
		}
		for _, ev := range events {
			var re agentv1.RuntimeEvent
			if err := proto.Unmarshal(ev.Data, &re); err != nil {
				// W1 契约：损坏记录必须显式 Retire 并计入缺口，不得静默推进。
				if rerr := c.spool.Retire(ev.Sequence, "unmarshal_failed"); rerr != nil {
					c.log().Warn("回收损坏事件失败", "sequence", ev.Sequence, "error", rerr)
				}
				c.noteSkipped(ev.Sequence)
				retired++
				continue
			}
			batch.Events = append(batch.Events, &re)
			c.recordSent(ev.Sequence, re.GetEventId())
			c.sentCount.Add(1)
			sentMax = ev.Sequence
			budget -= proto.Size(&re)
			if budget < 0 {
				budget = 0 // 单条超预算事件仍发送；gRPC 8MiB 上限兜底
			}
		}
		cursor = nextAfter
		if budget <= 0 {
			// 预算已耗尽：不能再用 maxBytes=0（=不限制）继续读，否则会把
			// 整个积压塞进一条消息。
			more = true
			break
		}
		if len(events) == requested {
			more = true
			continue
		}
		// ReadBatch 返回数量不足：可能已到队尾，也可能下一条记录超出剩余
		// 字节预算。用一次无预算探测区分，避免剩余积压等到下一条新事件。
		if probe, _, perr := c.spool.ReadBatch(cursor, 1, 0); perr == nil && len(probe) > 0 {
			more = true
		}
		break
	}
	if retired > 0 {
		c.recordSkipped()
	}
	if len(batch.Events) == 0 {
		// 只有损坏记录：游标已随显式 Retire 前进，继续排空（more=true），
		// 否则等待后续 ACK 的 signal()。
		return cursor, retired > 0 && cursor > after, nil
	}
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Events{Events: batch}}); err != nil {
		c.maybeRetirePoisonBatch(batch.Events[0].GetSequence(), err)
		return cursor, more, err
	}
	// 只有真正发出的 spool 序号才算“已发未确认”；本地 Retire 的损坏序号不影响看门狗。
	c.lastSentEvents.Store(sentMax)
	return cursor, more || retired > 0, nil
}

// bearerCredentials 把每 Agent 的随机令牌以 `authorization: Bearer <token>` 附加到
// 每个 RPC 的 metadata 上。令牌是唯一凭证，不进入日志、事件或 URL。
type bearerCredentials struct {
	token string
}

func (b bearerCredentials) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + b.token}, nil
}

// RequireTransportSecurity 返回 false：本地开发默认明文 gRPC，令牌本身即凭证。
func (b bearerCredentials) RequireTransportSecurity() bool { return false }

// NewBearerCredentials 构造发送 Bearer 令牌的 PerRPCCredentials。令牌为空时报错，
// 避免 Agent 在无凭证状态下连接 Backend。
func NewBearerCredentials(token string) (credentials.PerRPCCredentials, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("缺少 agent_token，请先运行 `axivow-agent enroll`")
	}
	return bearerCredentials{token: token}, nil
}

// NewBearerCredentialsFunc 构造每次 RPC 调用前重新读取令牌的凭证。重新 enroll
// 后无需重启 daemon：下一次连接/调用自动使用新令牌。
func NewBearerCredentialsFunc(token func() string) (credentials.PerRPCCredentials, error) {
	if token == nil || strings.TrimSpace(token()) == "" {
		return nil, errors.New("缺少 agent_token，请先运行 `axivow-agent enroll`")
	}
	return bearerCredentialsFunc(token), nil
}

type bearerCredentialsFunc func() string

func (b bearerCredentialsFunc) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + strings.TrimSpace(b())}, nil
}

// RequireTransportSecurity 返回 false：本地开发默认明文 gRPC，令牌本身即凭证。
func (b bearerCredentialsFunc) RequireTransportSecurity() bool { return false }
