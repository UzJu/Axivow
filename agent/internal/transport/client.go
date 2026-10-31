// Package transport 实现 Agent 到 Backend 的 gRPC 控制流客户端。
package transport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// Client 是 Agent 控制流客户端：把 spool 中的事件经 Connect 流上报，并按 ACK 清理。
type Client struct {
	logger         *slog.Logger
	conn           grpc.ClientConnInterface
	installationID string
	agentVersion   string
	os             string
	arch           string
	spool          *spool.Spool

	wake chan struct{}
}

func NewClient(logger *slog.Logger, conn grpc.ClientConnInterface, sp *spool.Spool, installationID, agentVersion, osName, arch string) *Client {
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
	}
}

// Enqueue 把事件放入本地 spool 并唤醒发送。
func (c *Client) Enqueue(event *agentv1.RuntimeEvent) {
	data, err := proto.Marshal(event)
	if err != nil {
		c.logger.Warn("序列化事件失败", "error", err)
		return
	}
	c.spool.Append(data)
	c.signal()
}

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
	hello := &agentv1.AgentHello{
		InstallationId:  c.installationID,
		AgentVersion:    c.agentVersion,
		Os:              c.os,
		Architecture:    c.arch,
		ProtocolVersion: "v1",
	}
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: hello}}); err != nil {
		return err
	}

	errCh := make(chan error, 1)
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

// recvLoop 接收 Welcome/ACK，ACK 后清理 spool。
func (c *Client) recvLoop(stream agentv1.AgentControlService_ConnectClient) error {
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		if ack := msg.GetAck(); ack != nil {
			c.spool.Ack(ack.AcknowledgedThroughSequence)
		}
	}
}

// sendLoop 周期性发送心跳与 spool 中待上报事件。
func (c *Client) sendLoop(ctx context.Context, stream agentv1.AgentControlService_ConnectClient) error {
	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-heartbeat.C:
			if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Heartbeat{
				Heartbeat: &agentv1.AgentHeartbeat{ObservedAtUnixNano: time.Now().UnixNano(), SpoolDepth: uint64(c.spool.Depth())},
			}}); err != nil {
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
	pending := c.spool.Pending(0, 500)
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
