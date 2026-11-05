// Package transport 实现 Agent 到 Backend 的 gRPC 控制流客户端。
package transport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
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
	// application. The handler must verify the signature before use.
	OnPolicy func(version string, expiresAtUnixNano int64, policyYAML, signature []byte) error
	// OnCommand returns the result the agent reports for a control command.
	OnCommand func(cmd *agentv1.ControlCommand) *agentv1.ActionResult
	// OnUpgradeOffer applies an offered release and returns the reported result.
	OnUpgradeOffer func(offer *agentv1.UpgradeOffer) *agentv1.UpgradeResult
	// OnConnect runs after a new stream is established. Asset snapshots are
	// queued in memory, so a snapshot enqueued on a stream that dies before it
	// is sent would otherwise be lost until the next discovery interval. The
	// daemon resends its cached snapshots here; it must not block.
	OnConnect func()
}

// Client is the Agent 控制流客户端：把 spool 中的事件经 Connect 流上报，并按 ACK 清理。
type Client struct {
	logger         *slog.Logger
	conn           grpc.ClientConnInterface
	installationID string
	agentVersion   string
	os             string
	arch           string
	spool          spool.Queue
	callbacks      Callbacks

	wake   chan struct{}
	outbox chan *agentv1.AgentMessage

	mu     sync.Mutex
	stream agentv1.AgentControlService_ConnectClient

	// stateMu guards fields mirrored into every heartbeat and resent on each
	// reconnect: capabilities, cached policy version and self-check status.
	stateMu       sync.RWMutex
	capabilities  []*agentv1.AgentCapability
	policyVersion string
	status        string
	heartbeat     time.Duration
}

func NewClient(logger *slog.Logger, conn grpc.ClientConnInterface, sp spool.Queue, installationID, agentVersion, osName, arch string) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	return &Client{
		logger:         logger,
		conn:           conn,
		spool:          sp,
		installationID: installationID,
		agentVersion:   agentVersion,
		os:             osName,
		arch:           arch,
		wake:           make(chan struct{}, 1),
		outbox:         make(chan *agentv1.AgentMessage, 32),
		heartbeat:      30 * time.Second,
	}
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

// Enqueue 把事件放入本地 spool 并唤醒发送。序号由 spool 分配并写入事件，
// 保证后端 ACK 的连续序号能推进 spool。
func (c *Client) Enqueue(event *agentv1.RuntimeEvent) {
	c.spool.AppendFunc(func(seq uint64) []byte {
		event.Sequence = seq
		data, err := proto.Marshal(event)
		if err != nil {
			c.logger.Warn("序列化事件失败", "error", err)
			return nil
		}
		return data
	})
	c.signal()
}

// SendCapabilities queues a capability report for the current stream.
func (c *Client) SendCapabilities(caps []*agentv1.AgentCapability) {
	select {
	case c.outbox <- &agentv1.AgentMessage{Body: &agentv1.AgentMessage_Capabilities{Capabilities: &agentv1.CapabilityReport{Capabilities: caps}}}:
	default:
		c.logger.Warn("发送队列已满，丢弃能力报告")
	}
}

// SendAssetSnapshot queues an asset snapshot for the current stream.
func (c *Client) SendAssetSnapshot(snap *agentv1.AssetSnapshot) {
	select {
	case c.outbox <- &agentv1.AgentMessage{Body: &agentv1.AgentMessage_AssetSnapshot{AssetSnapshot: snap}}:
	default:
		c.logger.Warn("发送队列已满，丢弃资产快照")
	}
}

// SendUpgradeResult queues an upgrade result frame. It is used for the
// post-restart confirmation produced by Installer.ConsumePending.
func (c *Client) SendUpgradeResult(res *agentv1.UpgradeResult) {
	if res == nil {
		return
	}
	select {
	case c.outbox <- &agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: res}}:
	default:
		c.logger.Warn("发送队列已满，丢弃升级结果")
	}
}

// Dropped returns the number of events evicted because the local queue was
// full; the daemon reports this as a coverage gap.
func (c *Client) Dropped() int { return c.spool.Dropped() }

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

// Run 打开 Connect 流并运行收发循环，直到 ctx 取消。
func (c *Client) Run(ctx context.Context) error {
	client := agentv1.NewAgentControlServiceClient(c.conn)
	stream, err := client.Connect(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.stream = stream
	c.mu.Unlock()

	hello := &agentv1.AgentHello{
		InstallationId:    c.installationID,
		AgentVersion:      c.agentVersion,
		Os:                c.os,
		Architecture:      c.arch,
		ProtocolVersion:   "v1",
		LastAckedSequence: c.spool.LastAcked(),
	}
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: hello}}); err != nil {
		return err
	}
	// Resend the capability report and any events buffered before this
	// connection; otherwise a reconnect would wait for the next wake signal.
	if caps, _, _, _ := c.snapshotState(); len(caps) > 0 {
		if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Capabilities{
			Capabilities: &agentv1.CapabilityReport{Capabilities: caps},
		}}); err != nil {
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
		return err
	}
	if more {
		// 重放超过一个批次时，让 sendLoop 继续排空而不是等下一条新事件。
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}

	errCh := make(chan error, 2)
	go func() { errCh <- c.recvLoop(stream) }()
	go func() { errCh <- c.sendLoop(ctx, stream, sentThrough) }()

	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
		// A cancelled context surfaces as a stream error; that is a clean
		// shutdown, not a transport failure.
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
}

// recvLoop 接收 Welcome/ACK/Policy/Command。
func (c *Client) recvLoop(stream agentv1.AgentControlService_ConnectClient) error {
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		switch body := msg.GetBody().(type) {
		case *agentv1.BackendMessage_Ack:
			c.spool.Ack(body.Ack.AcknowledgedThroughSequence)
		case *agentv1.BackendMessage_Policy:
			if c.callbacks.OnPolicy != nil {
				if err := c.callbacks.OnPolicy(body.Policy.PolicyVersion, body.Policy.ExpiresAtUnixNano, body.Policy.PolicyYaml, body.Policy.Signature); err != nil {
					c.logger.Warn("应用平台策略失败，保留原策略", "error", err)
				} else {
					c.logger.Info("已应用平台策略", "version", body.Policy.PolicyVersion)
				}
			}
		case *agentv1.BackendMessage_UpgradeOffer:
			offer := body.UpgradeOffer
			result := &agentv1.UpgradeResult{
				JobId:       offer.JobId,
				FromVersion: c.agentVersion,
				ToVersion:   offer.Version,
				Stage:       agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED,
				Outcome:     agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED,
				Reason:      "未配置升级处理程序",
			}
			if c.callbacks.OnUpgradeOffer != nil {
				if r := c.callbacks.OnUpgradeOffer(offer); r != nil {
					result = r
				}
			}
			if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: result}}); err != nil {
				return err
			}
		case *agentv1.BackendMessage_Command:
			cmd := body.Command
			result := &agentv1.ActionResult{
				ActionId:            cmd.CommandId,
				CommandId:           cmd.CommandId,
				Status:              agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED,
				Reason:              "未配置处理程序",
				CompletedAtUnixNano: time.Now().UnixNano(),
			}
			if c.callbacks.OnCommand != nil {
				if r := c.callbacks.OnCommand(cmd); r != nil {
					result = r
				}
			}
			if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_ActionResult{ActionResult: result}}); err != nil {
				return err
			}
		}
	}
}

// sendLoop 周期性发送心跳、待上报事件与外部排队的快照。
func (c *Client) sendLoop(ctx context.Context, stream agentv1.AgentControlService_ConnectClient, sentThrough uint64) error {
	_, _, _, interval := c.snapshotState()
	heartbeat := time.NewTicker(interval)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-heartbeat.C:
			_, policyVersion, status, _ := c.snapshotState()
			if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Heartbeat{
				Heartbeat: &agentv1.AgentHeartbeat{
					ObservedAtUnixNano: time.Now().UnixNano(),
					Status:             status,
					PolicyVersion:      policyVersion,
					SpoolDepth:         uint64(c.spool.Depth()),
					LastAckedSequence:  c.spool.LastAcked(),
				},
			}}); err != nil {
				return err
			}
		case msg := <-c.outbox:
			if err := stream.Send(msg); err != nil {
				return err
			}
		case <-c.wake:
			next, more, err := c.flush(stream, sentThrough)
			if err != nil {
				return err
			}
			sentThrough = next
			if more {
				// 队列里还有超过一个批次的积压：立刻再排一次唤醒，避免
				// 剩余事件等到下一条新事件到来才发送。
				select {
				case c.wake <- struct{}{}:
				default:
				}
			}
		}
	}
}

// 一个事件批次的边界。字节上限决定成败：gRPC 服务端按字节拒绝超限消息，
// 而被拒绝的批次永远不会被 ACK，会随重连无限重发。
const (
	maxEventBatchCount = 500
	maxEventBatchBytes = 1 << 20
)

// flush sends pending events newer than after and returns the highest sequence
// actually transmitted (or after when nothing was sent). more reports that the
// spool still holds unsent events, so the caller can drain it without waiting
// for a new event to arrive.
func (c *Client) flush(stream agentv1.AgentControlService_ConnectClient, after uint64) (uint64, bool, error) {
	if lastAcked := c.spool.LastAcked(); lastAcked > after {
		after = lastAcked
	}
	pending := c.spool.Pending(after, maxEventBatchCount)
	if len(pending) == 0 {
		return after, false, nil
	}
	batch := &agentv1.RuntimeEventBatch{}
	sent := after
	size := 0
	for _, ev := range pending {
		var re agentv1.RuntimeEvent
		if err := proto.Unmarshal(ev.Data, &re); err != nil {
			// 无法反序列化的事件永远发不出去；推进游标让它随 ACK 被清掉，
			// 否则它会永久阻塞其后的事件。
			c.logger.Warn("spool 中的事件无法解析，已跳过", "sequence", ev.Sequence, "error", err)
			if ev.Sequence > sent {
				sent = ev.Sequence
			}
			continue
		}
		// 单条事件本身超预算时仍单独发送：卡住它会阻塞其后所有事件。
		if len(batch.Events) > 0 && size+proto.Size(&re) > maxEventBatchBytes {
			break
		}
		batch.Events = append(batch.Events, &re)
		size += proto.Size(&re)
		if ev.Sequence > sent {
			sent = ev.Sequence
		}
	}
	if len(batch.Events) == 0 {
		return sent, false, nil
	}
	more := len(pending) == maxEventBatchCount || len(batch.Events) < len(pending)
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Events{Events: batch}}); err != nil {
		return sent, more, err
	}
	return sent, more, nil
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
