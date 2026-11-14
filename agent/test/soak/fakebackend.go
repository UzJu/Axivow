package main

import (
	"context"
	"net"
	"sync"
	"sync/atomic"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// ackMode 是 soak 假 Backend 对每个批次采用的 ACK 语义。
type ackMode int

const (
	// ackMax 复现当前 Backend：ACK 批次内最大 sequence。
	ackMax ackMode = iota
	// ackNone 只记录不 ACK，制造积压。
	ackNone
	// ackBeyondNext ACK 一个远超已分配序号的 sequence，验证 Agent 拒绝越界 ACK
	// 且不会因此永久卡死。
	ackBeyondNext
)

func (m ackMode) String() string {
	switch m {
	case ackNone:
		return "ack_none"
	case ackBeyondNext:
		return "ack_beyond_next"
	default:
		return "ack_max"
	}
}

// fakeBackend 是 soak 进程内的 bufconn gRPC 假 Backend：只实现
// AgentControlService.Connect 的双向流，并支持运行时切换 ACK 模式与主动断流。
type fakeBackend struct {
	agentv1.UnimplementedAgentControlServiceServer

	lis *bufconn.Listener
	gs  *grpc.Server

	mu          sync.Mutex
	mode        ackMode
	beyondDelta uint64
	kicks       map[uint64]chan struct{}
	nextKick    uint64
	closed      bool

	batches  atomic.Uint64
	events   atomic.Uint64
	lastAck  atomic.Uint64
	acks     atomic.Uint64
	rejected atomic.Uint64
}

func startFakeBackend() *fakeBackend {
	lis := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	b := &fakeBackend{
		lis:         lis,
		gs:          gs,
		mode:        ackMax,
		beyondDelta: 1_000_000,
		kicks:       map[uint64]chan struct{}{},
	}
	agentv1.RegisterAgentControlServiceServer(gs, b)
	go func() { _ = gs.Serve(lis) }()
	return b
}

// dial 返回连接到假 Backend 的 gRPC 客户端连接。
func (b *fakeBackend) dial() (*grpc.ClientConn, error) {
	return grpc.NewClient(
		"passthrough:///bufconn",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			return b.lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
}

// setMode 原子替换 ACK 模式，对后续批次生效。
func (b *fakeBackend) setMode(m ackMode) {
	b.mu.Lock()
	b.mode = m
	b.mu.Unlock()
}

// currentMode 返回当前 ACK 模式，用于采样与诊断。
func (b *fakeBackend) currentMode() ackMode {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.mode
}

// disconnectAll 断开当前所有流（相当于服务端重启/网络中断）。客户端应重连并
// 从 lastAcked 之后重放未确认事件。
func (b *fakeBackend) disconnectAll() {
	b.mu.Lock()
	kicks := make([]chan struct{}, 0, len(b.kicks))
	for id, ch := range b.kicks {
		kicks = append(kicks, ch)
		delete(b.kicks, id)
	}
	b.mu.Unlock()
	for _, ch := range kicks {
		close(ch)
	}
}

func (b *fakeBackend) close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	kicks := make([]chan struct{}, 0, len(b.kicks))
	for id, ch := range b.kicks {
		kicks = append(kicks, ch)
		delete(b.kicks, id)
	}
	b.mu.Unlock()
	for _, ch := range kicks {
		close(ch)
	}
	b.gs.Stop()
	_ = b.lis.Close()
}

// Connect 实现双向控制流：先回 Welcome，随后记录批次并按当前 ACK 模式回 ACK。
func (b *fakeBackend) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	done := make(chan struct{})
	defer close(done)

	kick := b.registerKick()
	defer b.unregisterKick(kick)

	if err := stream.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Welcome{Welcome: &agentv1.AgentWelcome{
			EndpointId: "soak-endpoint",
		}},
	}); err != nil {
		return err
	}

	type recvResult struct {
		msg *agentv1.AgentMessage
		err error
	}
	recvCh := make(chan recvResult, 1)
	go func() {
		for {
			msg, err := stream.Recv()
			select {
			case recvCh <- recvResult{msg: msg, err: err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-kick:
			return status.Error(codes.Unavailable, "soak injected disconnect")
		case r := <-recvCh:
			if r.err != nil {
				return r.err
			}
			batch := r.msg.GetEvents()
			if batch == nil {
				continue
			}
			b.batches.Add(1)
			b.events.Add(uint64(len(batch.GetEvents())))

			b.mu.Lock()
			mode := b.mode
			delta := b.beyondDelta
			b.mu.Unlock()

			ack, ok := ackFor(mode, delta, batch)
			if !ok {
				continue
			}
			if ack.GetRejected() != nil {
				b.rejected.Add(1)
			} else if seq := ack.GetAcknowledgedThroughSequence(); seq > 0 {
				updateMax(&b.lastAck, seq)
			}
			b.acks.Add(1)
			if err := stream.Send(&agentv1.BackendMessage{
				Body: &agentv1.BackendMessage_Ack{Ack: ack},
			}); err != nil {
				return err
			}
		}
	}
}

func (b *fakeBackend) registerKick() chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextKick++
	ch := make(chan struct{})
	b.kicks[b.nextKick] = ch
	return ch
}

func (b *fakeBackend) unregisterKick(ch chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, cur := range b.kicks {
		if cur == ch {
			delete(b.kicks, id)
			return
		}
	}
}

func ackFor(mode ackMode, beyondDelta uint64, batch *agentv1.RuntimeEventBatch) (*agentv1.AgentAck, bool) {
	switch mode {
	case ackNone:
		return nil, false
	case ackBeyondNext:
		maxSeq := uint64(0)
		for _, ev := range batch.GetEvents() {
			if ev.GetSequence() > maxSeq {
				maxSeq = ev.GetSequence()
			}
		}
		return &agentv1.AgentAck{AcknowledgedThroughSequence: maxSeq + beyondDelta}, true
	default:
		ack := &agentv1.AgentAck{}
		for _, ev := range batch.GetEvents() {
			ack.AcceptedEventIds = append(ack.AcceptedEventIds, ev.GetEventId())
			if ev.GetSequence() > ack.AcknowledgedThroughSequence {
				ack.AcknowledgedThroughSequence = ev.GetSequence()
			}
		}
		return ack, true
	}
}

func updateMax(dst *atomic.Uint64, v uint64) {
	for {
		cur := dst.Load()
		if v <= cur || dst.CompareAndSwap(cur, v) {
			return
		}
	}
}

var _ agentv1.AgentControlServiceServer = (*fakeBackend)(nil)
