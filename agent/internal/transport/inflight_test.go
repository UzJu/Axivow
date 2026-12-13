package transport

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// windowServer 只在前两个批次到齐后等待 release 再 ACK 第一批，
// 模拟“Backend 慢但没有死”的场景；心跳始终回执，避免看门狗先触发。
type windowServer struct {
	agentv1.UnimplementedAgentControlServiceServer
	batches    chan int
	heartbeats chan struct{}
	release    chan struct{}
	mu         sync.Mutex
}

func (s *windowServer) send(stream agentv1.AgentControlService_ConnectServer, msg *agentv1.BackendMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return stream.Send(msg)
}

func (s *windowServer) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	}
	if err := s.send(stream, &agentv1.BackendMessage{Body: &agentv1.BackendMessage_Welcome{
		Welcome: &agentv1.AgentWelcome{EndpointId: "ep-1"},
	}}); err != nil {
		return err
	}
	first := true
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		if hb := msg.GetHeartbeat(); hb != nil {
			select {
			case s.heartbeats <- struct{}{}:
			default:
			}
			if err := s.send(stream, &agentv1.BackendMessage{Body: &agentv1.BackendMessage_HeartbeatAck{
				HeartbeatAck: &agentv1.AgentHeartbeatAck{ObservedAtUnixNano: hb.GetObservedAtUnixNano()},
			}}); err != nil {
				return err
			}
			continue
		}
		batch := msg.GetEvents()
		if batch == nil {
			continue
		}
		select {
		case s.batches <- len(batch.Events):
		default:
		}
		if !first {
			continue
		}
		first = false
		var max uint64
		for _, e := range batch.Events {
			if e.Sequence > max {
				max = e.Sequence
			}
		}
		go func(max uint64) {
			<-s.release
			_ = s.send(stream, &agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{
				Ack: &agentv1.AgentAck{AcknowledgedThroughSequence: max},
			}})
		}(max)
	}
}

func TestInflightWindowCapsUnackedBatchesAndKeepsHeartbeat(t *testing.T) {
	srv := &windowServer{
		batches:    make(chan int, 8),
		heartbeats: make(chan struct{}, 8),
		release:    make(chan struct{}),
	}
	conn := startServer(t, srv)
	sp := spool.NewSpool(5000)
	client := NewClient(slog.New(slog.NewTextHandler(io.Discard, nil)), conn, sp, "inst-1", "0.8.42", "linux", "amd64")
	// 心跳周期同时决定停滞看门狗的阈值（2 个周期，最迟 3 个周期触发）。
	// 本用例有未 ACK 批次，周期过短会让 CI 上正常的调度抖动被误判为流停滞。
	client.SetHeartbeatInterval(250 * time.Millisecond)
	for i := 0; i < maxEventBatchCount*2+100; i++ {
		client.Enqueue(&agentv1.RuntimeEvent{EventId: fmt.Sprintf("e-%d", i), NativeEventName: "PreToolUse"})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go client.Run(ctx) //nolint:errcheck // 测试只关心发送节奏

	for i := 0; i < 2; i++ {
		select {
		case <-srv.batches:
		case <-time.After(2 * time.Second):
			t.Fatalf("第 %d 个批次未到达", i+1)
		}
	}
	select {
	case <-srv.heartbeats:
	case <-time.After(time.Second):
		t.Fatal("窗口满时心跳停止发送")
	}
	select {
	case n := <-srv.batches:
		t.Fatalf("窗口满时仍发送了第 3 个批次（%d 条）", n)
	case <-time.After(200 * time.Millisecond):
	}

	close(srv.release)
	select {
	case <-srv.batches:
	case <-time.After(time.Second):
		t.Fatal("ACK 之后未恢复发送")
	}
}
