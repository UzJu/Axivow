// Package backend 提供基于 bufconn 的进程内假 Backend，用于 Agent 传输层
// 单元/组件测试。它只实现 AgentControlService.Connect 的双向流，不提供
// enroll、认证或持久化。
package backend

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// AckMode 控制假 Backend 对每个 RuntimeEventBatch 的 ACK 语义。
type AckMode int

const (
	// MaxSeq 复现当前 Backend 行为：ACK 批次内最大 sequence，不证明中间连续。
	// 对应 W4 handleAck 的范围校验；Agent 不能把它当成所有中间事件已投递。
	MaxSeq AckMode = iota
	// Contiguous 只 ACK 已连续接受的最大 sequence，用于验证严格连续性语义。
	Contiguous
	// AckNone 只记录不 ACK，用于背压测试。
	AckNone
	// AckReject 回 Rejected，不推进 sequence；W1 必须把拒绝原因计入 Stats()。
	AckReject
	// AckBeyondNext ACK 一个大于 spool NextSequence 的序号，用于验证 W1 的越界 ACK
	// 范围校验不会让队列永久不可发。
	AckBeyondNext
	// MaxSeqWithGap ACK 最大 sequence，但从 AcceptedEventIds 中漏掉 GapSequence，
	// 用于验证 Agent 不会把“max ACK”误当成所有中间事件已接受。
	MaxSeqWithGap
)

// Behavior 描述假 Backend 的行为。零值等价于 MaxSeq + 最小 Welcome。
type Behavior struct {
	Welcome                *agentv1.AgentWelcome
	Policy                 *agentv1.PolicySnapshot
	RequireBearer          string
	Unauthenticated        bool
	AckMode                AckMode
	AckDelay               time.Duration
	DisconnectAfterBatches int
	Reject                 *agentv1.AckRejection
	GapSequence            uint64
	BeyondNextSequence     uint64 // AckBeyondNext 使用；为 0 时取批次最大序号 + 100
}

// Backend 是运行中的假 Backend。所有导出方法并发安全。
type Backend struct {
	agentv1.UnimplementedAgentControlServiceServer

	lis *bufconn.Listener
	gs  *grpc.Server
	beh Behavior

	mu      sync.Mutex
	hellos  []*agentv1.AgentHello
	batches []*agentv1.RuntimeEventBatch
	acks    int

	closeOnce sync.Once
}

// Start 在 bufconn 上启动假 Backend，并在测试结束时自动关闭。
func Start(tb testing.TB, beh Behavior) *Backend {
	tb.Helper()
	lis := bufconn.Listen(1 << 20)
	b := &Backend{lis: lis, gs: grpc.NewServer(), beh: beh}
	agentv1.RegisterAgentControlServiceServer(b.gs, b)
	go func() { _ = b.gs.Serve(lis) }()
	tb.Cleanup(b.Close)
	return b
}

// Dial 返回连接该假 Backend 的 gRPC 客户端连接，测试结束时自动关闭。
func (b *Backend) Dial(tb testing.TB) *grpc.ClientConn {
	tb.Helper()
	conn, err := grpc.NewClient(
		"passthrough:///bufconn",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			return b.lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		tb.Fatalf("testkit/backend: dial 失败: %v", err)
	}
	tb.Cleanup(func() { _ = conn.Close() })
	return conn
}

// SetBehavior 原子替换运行中的行为配置；新配置对后续批次生效。
func (b *Backend) SetBehavior(beh Behavior) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.beh = beh
}

// Hellos 返回按到达顺序记录的全部 AgentHello 深拷贝。
func (b *Backend) Hellos() []*agentv1.AgentHello {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*agentv1.AgentHello, len(b.hellos))
	for i, h := range b.hellos {
		out[i] = proto.Clone(h).(*agentv1.AgentHello)
	}
	return out
}

// Batches 返回按到达顺序记录的全部 RuntimeEventBatch 深拷贝。
func (b *Backend) Batches() []*agentv1.RuntimeEventBatch {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*agentv1.RuntimeEventBatch, len(b.batches))
	for i, batch := range b.batches {
		out[i] = proto.Clone(batch).(*agentv1.RuntimeEventBatch)
	}
	return out
}

// AcksSent 返回已发送的 ACK 帧数（含 Rejected）。
func (b *Backend) AcksSent() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.acks
}

// WaitBatches 等待至少 n 个批次到达，或 ctx 结束。
func (b *Backend) WaitBatches(ctx context.Context, n int) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		b.mu.Lock()
		got := len(b.batches)
		b.mu.Unlock()
		if got >= n {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Close 停止 gRPC 服务并关闭监听，可重复调用。
func (b *Backend) Close() {
	b.closeOnce.Do(func() {
		b.gs.Stop()
		_ = b.lis.Close()
	})
}

// Connect 处理一条 Agent 双向流。多个连接各自一个 goroutine。
func (b *Backend) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	b.mu.Lock()
	beh := b.beh
	b.mu.Unlock()

	md, _ := metadata.FromIncomingContext(stream.Context())
	if beh.Unauthenticated {
		return status.Error(codes.Unauthenticated, "invalid token")
	}
	if beh.RequireBearer != "" {
		got := md.Get("authorization")
		if len(got) != 1 || got[0] != "Bearer "+beh.RequireBearer {
			return status.Error(codes.Unauthenticated, "invalid token")
		}
	}

	first, err := stream.Recv()
	if err != nil {
		return err
	}
	hello := first.GetHello()
	if hello == nil {
		return status.Error(codes.InvalidArgument, "hello required")
	}
	b.mu.Lock()
	b.hellos = append(b.hellos, proto.Clone(hello).(*agentv1.AgentHello))
	b.mu.Unlock()

	welcome := beh.Welcome
	if welcome == nil {
		welcome = &agentv1.AgentWelcome{EndpointId: "fake-endpoint", ServerTimeUnixNano: time.Now().UnixNano()}
	}
	if err := stream.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Welcome{Welcome: proto.Clone(welcome).(*agentv1.AgentWelcome)},
	}); err != nil {
		return err
	}
	if beh.Policy != nil {
		if err := stream.Send(&agentv1.BackendMessage{
			Body: &agentv1.BackendMessage_Policy{Policy: proto.Clone(beh.Policy).(*agentv1.PolicySnapshot)},
		}); err != nil {
			return err
		}
	}

	batches := 0
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		batch := msg.GetEvents()
		if batch == nil {
			continue
		}
		batches++
		b.mu.Lock()
		b.batches = append(b.batches, proto.Clone(batch).(*agentv1.RuntimeEventBatch))
		beh = b.beh
		b.mu.Unlock()

		if beh.DisconnectAfterBatches > 0 && batches >= beh.DisconnectAfterBatches {
			return status.Error(codes.Unavailable, "injected disconnect")
		}
		if beh.AckDelay > 0 {
			time.Sleep(beh.AckDelay)
		}
		for _, ack := range acksFor(beh, batch) {
			b.mu.Lock()
			b.acks++
			b.mu.Unlock()
			if err := stream.Send(&agentv1.BackendMessage{
				Body: &agentv1.BackendMessage_Ack{Ack: ack},
			}); err != nil {
				return err
			}
		}
	}
}

func acksFor(beh Behavior, batch *agentv1.RuntimeEventBatch) []*agentv1.AgentAck {
	switch beh.AckMode {
	case AckNone:
		return nil
	case AckReject:
		rej := beh.Reject
		if rej == nil {
			rej = &agentv1.AckRejection{Reason: "injected rejection"}
		}
		return []*agentv1.AgentAck{{Rejected: []*agentv1.AckRejection{proto.Clone(rej).(*agentv1.AckRejection)}}}
	case AckBeyondNext:
		next := beh.BeyondNextSequence
		if next == 0 {
			next = ackMax(batch).AcknowledgedThroughSequence + 100
		}
		return []*agentv1.AgentAck{{AcknowledgedThroughSequence: next}}
	case Contiguous:
		ack := &agentv1.AgentAck{}
		for _, e := range batch.GetEvents() {
			if e.GetSequence() != ack.AcknowledgedThroughSequence+1 {
				break
			}
			ack.AcknowledgedThroughSequence = e.GetSequence()
			ack.AcceptedEventIds = append(ack.AcceptedEventIds, e.GetEventId())
		}
		return []*agentv1.AgentAck{ack}
	case MaxSeqWithGap:
		ack := ackMax(batch)
		gapID := eventIDForSequence(batch, beh.GapSequence)
		if gapID != "" {
			filtered := ack.AcceptedEventIds[:0]
			for _, id := range ack.AcceptedEventIds {
				if id != gapID {
					filtered = append(filtered, id)
				}
			}
			ack.AcceptedEventIds = filtered
		}
		return []*agentv1.AgentAck{ack}
	default:
		return []*agentv1.AgentAck{ackMax(batch)}
	}
}

func ackMax(batch *agentv1.RuntimeEventBatch) *agentv1.AgentAck {
	ack := &agentv1.AgentAck{}
	for _, e := range batch.GetEvents() {
		if e == nil {
			continue
		}
		ack.AcceptedEventIds = append(ack.AcceptedEventIds, e.GetEventId())
		if e.GetSequence() > ack.AcknowledgedThroughSequence {
			ack.AcknowledgedThroughSequence = e.GetSequence()
		}
	}
	return ack
}

func eventIDForSequence(batch *agentv1.RuntimeEventBatch, seq uint64) string {
	for _, e := range batch.GetEvents() {
		if e.GetSequence() == seq {
			return e.GetEventId()
		}
	}
	return ""
}

// 编译期断言：Backend 满足生成的 gRPC 服务接口。
var _ agentv1.AgentControlServiceServer = (*Backend)(nil)
