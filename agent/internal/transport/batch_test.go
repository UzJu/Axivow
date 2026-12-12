package transport

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// batchCountingServer 记录每个事件批次的条数，并立即 ACK，允许客户端继续发送。
type batchCountingServer struct {
	agentv1.UnimplementedAgentControlServiceServer
	batches chan int
}

func (s *batchCountingServer) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	}
	if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Welcome{
		Welcome: &agentv1.AgentWelcome{EndpointId: "ep-1"},
	}}); err != nil {
		return err
	}
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		batch := msg.GetEvents()
		if batch == nil {
			continue
		}
		select {
		case s.batches <- len(batch.Events):
		default:
		}
		var max uint64
		for _, e := range batch.Events {
			if e.Sequence > max {
				max = e.Sequence
			}
		}
		if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{
			Ack: &agentv1.AgentAck{AcknowledgedThroughSequence: max},
		}}); err != nil {
			return err
		}
	}
}

// TestThousandEventsFitOneBatch 锁定上报吞吐：1000 条小事件应在一个批次内
// 发出，把积压回放的往返次数减半；端侧内存仍由窗口限制为每批 1 MiB、在途
// 共 2 MiB，不靠放大字节数换取速度。
func TestThousandEventsFitOneBatch(t *testing.T) {
	srv := &batchCountingServer{batches: make(chan int, 4)}
	conn := startServer(t, srv)
	sp := spool.NewSpool(5000)
	client := NewClient(slog.New(slog.NewTextHandler(io.Discard, nil)), conn, sp, "inst-1", "0.8.42", "linux", "amd64")
	for i := 0; i < 1000; i++ {
		client.Enqueue(&agentv1.RuntimeEvent{EventId: fmt.Sprintf("e-%d", i), NativeEventName: "PreToolUse"})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go client.Run(ctx) //nolint:errcheck // 测试只关心批次边界

	select {
	case n := <-srv.batches:
		if n != 1000 {
			t.Fatalf("首个批次 %d 条，期望 1000", n)
		}
	case <-time.After(time.Second):
		t.Fatal("未收到事件批次")
	}
	select {
	case n := <-srv.batches:
		t.Fatalf("1000 条事件被拆成多个批次，第二个批次 %d 条", n)
	case <-time.After(300 * time.Millisecond):
	}
}
