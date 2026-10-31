package transport

import (
	"context"
	"log/slog"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// fakeServer 模拟 Backend 的 Connect 流：收 Hello → 回 Welcome → 收事件 → 回 ACK。
type fakeServer struct {
	agentv1.UnimplementedAgentControlServiceServer
	gotEvents int
}

func (s *fakeServer) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	if _, err := stream.Recv(); err != nil { // Hello
		return err
	}
	if err := stream.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Welcome{Welcome: &agentv1.AgentWelcome{EndpointId: "ep-1"}},
	}); err != nil {
		return err
	}
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		if batch := msg.GetEvents(); batch != nil {
			s.gotEvents += len(batch.Events)
			var max uint64
			for _, e := range batch.Events {
				if e.Sequence > max {
					max = e.Sequence
				}
			}
			if err := stream.Send(&agentv1.BackendMessage{
				Body: &agentv1.BackendMessage_Ack{Ack: &agentv1.AgentAck{AcknowledgedThroughSequence: max}},
			}); err != nil {
				return err
			}
		}
	}
}

func startFakeServer(t *testing.T) (*fakeServer, *grpc.ClientConn) {
	t.Helper()
	srv := &fakeServer{}
	gs := grpc.NewServer()
	agentv1.RegisterAgentControlServiceServer(gs, srv)
	lis := bufconn.Listen(1024 * 1024)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return srv, conn
}

func TestClientReportsEventsAndAcks(t *testing.T) {
	srv, conn := startFakeServer(t)
	sp := spool.NewSpool(100)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	for _, name := range []string{"PreToolUse", "PostToolUse"} {
		client.Enqueue(&agentv1.RuntimeEvent{
			EventId:            "e-" + name,
			Sequence:           uint64(sp.Depth()) + 1,
			AgentProduct:       "claude-code",
			Surface:            "cli",
			NativeEventName:    name,
			ObservedAtUnixNano: time.Now().UnixNano(),
		})
	}
	if err := client.Run(ctx); err != nil && err != context.DeadlineExceeded {
		t.Fatalf("Run: %v", err)
	}

	// 事件已被上报，spool 被 ACK 清理。
	deadline := time.Now().Add(2 * time.Second)
	for srv.gotEvents < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if srv.gotEvents != 2 {
		t.Fatalf("服务端收到 %d 条事件，期望 2", srv.gotEvents)
	}
	deadline = time.Now().Add(2 * time.Second)
	for sp.Depth() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if sp.Depth() != 0 {
		t.Fatalf("spool 未按 ACK 清理，Depth=%d", sp.Depth())
	}
}
