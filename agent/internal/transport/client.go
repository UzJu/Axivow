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
	}
}

// SetCallbacks installs policy/command handlers before Run.
func (c *Client) SetCallbacks(cb Callbacks) { c.callbacks = cb }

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

// Dropped returns the number of events evicted because the local queue was
// full; the daemon reports this as a coverage gap.
func (c *Client) Dropped() int { return c.spool.Dropped() }

func (c *Client) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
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

	errCh := make(chan error, 2)
	go func() { errCh <- c.recvLoop(stream) }()
	go func() { errCh <- c.sendLoop(ctx, stream) }()

	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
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
func (c *Client) sendLoop(ctx context.Context, stream agentv1.AgentControlService_ConnectClient) error {
	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-heartbeat.C:
			if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Heartbeat{
				Heartbeat: &agentv1.AgentHeartbeat{
					ObservedAtUnixNano: time.Now().UnixNano(),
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
			if err := c.flush(stream); err != nil {
				return err
			}
		}
	}
}

func (c *Client) flush(stream agentv1.AgentControlService_ConnectClient) error {
	pending := c.spool.Pending(c.spool.LastAcked(), 500)
	if len(pending) == 0 {
		return nil
	}
	batch := &agentv1.RuntimeEventBatch{}
	for _, ev := range pending {
		var re agentv1.RuntimeEvent
		if err := proto.Unmarshal(ev.Data, &re); err != nil {
			continue
		}
		batch.Events = append(batch.Events, &re)
	}
	return stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Events{Events: batch}})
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
