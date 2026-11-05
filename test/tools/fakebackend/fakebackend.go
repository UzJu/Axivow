// Package fakebackend 提供进程内、脚本化的 Agent 控制面，供 L2/L3 测试验证
// 事件上报、ACK 与策略下发闭环。它只实现 AgentControlService.Connect 的双向流，
// 不提供 enroll、认证或持久化。
package fakebackend

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// 编译期断言：Server 必须满足生成的 gRPC 服务接口。
var _ agentv1.AgentControlServiceServer = (*Server)(nil)

// Script 描述 fake backend 对 Agent 消息的脚本化响应。
// 所有字段在 Start 时深拷贝，之后修改原始值不会影响运行中的 Server。
type Script struct {
	// Welcome 是收到 AgentHello 后发送的 Welcome；为 nil 时发送最小合法 Welcome。
	Welcome *agentv1.AgentWelcome
	// PolicySnapshot 在 Welcome 之后发送；为 nil 时不发送策略。
	PolicySnapshot *agentv1.PolicySnapshot
	// RejectAck 非 nil 时，对每个 RuntimeEventBatch 回一个携带该拒绝项的
	// AgentAck（Rejected 字段），而不是普通 ACK。
	RejectAck *agentv1.AckRejection
}

// Server 是运行中的 fake backend。所有导出的读取方法并发安全。
type Server struct {
	// 嵌入未实现的服务，满足前向兼容所需的 mustEmbed 方法。
	agentv1.UnimplementedAgentControlServiceServer

	grpcServer *grpc.Server
	listener   *bufconn.Listener
	addr       string
	script     Script

	mu       sync.Mutex
	hellos   []*agentv1.AgentHello
	events   []*agentv1.RuntimeEventBatch
	acksSent int

	closeOnce sync.Once
}

// Start 在 bufconn 上启动 fake backend 并开始处理 Connect 流。
func Start(script Script) (*Server, error) {
	listener := bufconn.Listen(1 << 20)
	s := &Server{
		listener: listener,
		addr:     listener.Addr().String(),
		script:   cloneScript(script),
	}
	s.grpcServer = grpc.NewServer()
	agentv1.RegisterAgentControlServiceServer(s.grpcServer, s)
	go func() {
		// Serve 在 Stop 时返回错误，属正常关闭，无需处理。
		_ = s.grpcServer.Serve(listener)
	}()
	return s, nil
}

// Addr 返回底层 bufconn 监听地址（"bufnet"）。该地址不能被进程外客户端解析，
// 测试代码应使用 Dial 或同一个 bufconn listener 建立连接。
func (s *Server) Addr() string {
	return s.addr
}

// Dial 返回连接该 fake backend 的 gRPC 客户端连接，调用方负责关闭。
func (s *Server) Dial() (*grpc.ClientConn, error) {
	return grpc.NewClient(
		"passthrough:///bufconn",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			return s.listener.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
}

// Close 停止 gRPC 服务并关闭监听，可重复调用。
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		s.grpcServer.Stop()
		_ = s.listener.Close()
	})
}

// Hellos 返回按到达顺序记录的全部 AgentHello 快照。
func (s *Server) Hellos() []*agentv1.AgentHello {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*agentv1.AgentHello, len(s.hellos))
	copy(out, s.hellos)
	return out
}

// Events 返回按到达顺序记录的全部 RuntimeEventBatch 快照。
func (s *Server) Events() []*agentv1.RuntimeEventBatch {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*agentv1.RuntimeEventBatch, len(s.events))
	copy(out, s.events)
	return out
}

// AcksSent 返回已发送的成功 ACK 数量，拒绝帧不计入。
func (s *Server) AcksSent() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acksSent
}

// Connect 处理一条 Agent 双向流。多个连接各自一个 goroutine，记录与发送互不阻塞。
func (s *Server) Connect(stream grpc.BidiStreamingServer[agentv1.AgentMessage, agentv1.BackendMessage]) error {
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch body := msg.GetBody().(type) {
		case *agentv1.AgentMessage_Hello:
			if body.Hello == nil {
				continue
			}
			s.recordHello(body.Hello)
			if err := s.sendWelcome(stream); err != nil {
				return err
			}
		case *agentv1.AgentMessage_Events:
			if body.Events == nil {
				continue
			}
			s.recordEvents(body.Events)
			if err := s.respondToBatch(stream, body.Events); err != nil {
				return err
			}
		default:
			// 其他帧（Heartbeat、Capabilities、AssetSnapshot、ActionResult、
			// UpgradeResult）不参与本 fake backend 的闭环，直接忽略。
		}
	}
}

// sendWelcome 发送 Welcome，随后按脚本发送 PolicySnapshot。
func (s *Server) sendWelcome(stream grpc.BidiStreamingServer[agentv1.AgentMessage, agentv1.BackendMessage]) error {
	welcome := s.script.Welcome
	if welcome != nil {
		welcome = proto.Clone(welcome).(*agentv1.AgentWelcome)
	} else {
		welcome = &agentv1.AgentWelcome{
			EndpointId:         "fake-endpoint",
			ServerTimeUnixNano: time.Now().UnixNano(),
		}
	}
	if err := stream.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Welcome{Welcome: welcome},
	}); err != nil {
		return err
	}
	if s.script.PolicySnapshot == nil {
		return nil
	}
	policy := proto.Clone(s.script.PolicySnapshot).(*agentv1.PolicySnapshot)
	return stream.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Policy{Policy: policy},
	})
}

// respondToBatch 记录批次并回复 ACK 或拒绝。
// proto 契约没有顶层拒绝帧，拒绝项通过 AgentAck.Rejected 承载。
func (s *Server) respondToBatch(stream grpc.BidiStreamingServer[agentv1.AgentMessage, agentv1.BackendMessage], batch *agentv1.RuntimeEventBatch) error {
	var ack *agentv1.AgentAck
	countAck := false
	if s.script.RejectAck != nil {
		ack = &agentv1.AgentAck{
			Rejected: []*agentv1.AckRejection{
				proto.Clone(s.script.RejectAck).(*agentv1.AckRejection),
			},
		}
	} else {
		ack = buildAck(batch)
		countAck = true
	}
	// 先计数再发送：客户端收到 ACK 后读取 AcksSent 不会与发送方竞态。
	if countAck {
		s.mu.Lock()
		s.acksSent++
		s.mu.Unlock()
	}
	return stream.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Ack{Ack: ack},
	})
}

// buildAck 按真实 Backend 的语义构造 ACK：接受全部事件 ID 并推进到最高序号。
func buildAck(batch *agentv1.RuntimeEventBatch) *agentv1.AgentAck {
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

func (s *Server) recordHello(hello *agentv1.AgentHello) {
	cloned := proto.Clone(hello).(*agentv1.AgentHello)
	s.mu.Lock()
	s.hellos = append(s.hellos, cloned)
	s.mu.Unlock()
}

func (s *Server) recordEvents(batch *agentv1.RuntimeEventBatch) {
	cloned := proto.Clone(batch).(*agentv1.RuntimeEventBatch)
	s.mu.Lock()
	s.events = append(s.events, cloned)
	s.mu.Unlock()
}

// cloneScript 深拷贝脚本，隔离调用方与运行中 Server 的状态。
func cloneScript(script Script) Script {
	out := Script{}
	if script.Welcome != nil {
		out.Welcome = proto.Clone(script.Welcome).(*agentv1.AgentWelcome)
	}
	if script.PolicySnapshot != nil {
		out.PolicySnapshot = proto.Clone(script.PolicySnapshot).(*agentv1.PolicySnapshot)
	}
	if script.RejectAck != nil {
		out.RejectAck = proto.Clone(script.RejectAck).(*agentv1.AckRejection)
	}
	return out
}
