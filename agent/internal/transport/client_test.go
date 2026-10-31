package transport

import (
	"context"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// fakeServer 模拟 Backend 的 Connect 流：校验 Bearer metadata → 收 Hello → 回
// Welcome → 收事件 → 回 ACK。
type fakeServer struct {
	agentv1.UnimplementedAgentControlServiceServer
	gotEvents atomic.Int64
	authCh    chan []string
}

func (s *fakeServer) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	md, _ := metadata.FromIncomingContext(stream.Context())
	if s.authCh != nil {
		select {
		case s.authCh <- md.Get("authorization"):
		default:
		}
	}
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
			s.gotEvents.Add(int64(len(batch.Events)))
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

func startFakeServer(t *testing.T, opts ...grpc.DialOption) (*fakeServer, *grpc.ClientConn) {
	t.Helper()
	srv := &fakeServer{authCh: make(chan []string, 1)}
	gs := grpc.NewServer()
	agentv1.RegisterAgentControlServiceServer(gs, srv)
	lis := bufconn.Listen(1024 * 1024)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)

	opts = append([]grpc.DialOption{
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	}, opts...)
	conn, err := grpc.NewClient("passthrough:///bufconn", opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return srv, conn
}

func TestClientReportsEventsAndAcks(t *testing.T) {
	srv, conn := startFakeServer(t, grpc.WithPerRPCCredentials(mustBearer(t, "tok-1")))
	sp := spool.NewSpool(100)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	for _, name := range []string{"PreToolUse", "PostToolUse"} {
		client.Enqueue(&agentv1.RuntimeEvent{
			EventId:            "e-" + name,
			AgentProduct:       "claude-code",
			Surface:            "cli",
			NativeEventName:    name,
			ObservedAtUnixNano: time.Now().UnixNano(),
		})
	}
	if err := client.Run(ctx); err != nil && err != context.DeadlineExceeded {
		t.Fatalf("Run: %v", err)
	}

	// 服务端收到 `authorization: Bearer <token>` metadata。
	select {
	case got := <-srv.authCh:
		if len(got) != 1 || got[0] != "Bearer tok-1" {
			t.Fatalf("authorization metadata = %v，期望 [Bearer tok-1]", got)
		}
	default:
		t.Fatal("服务端未收到 authorization metadata")
	}

	// 事件已被上报，spool 被 ACK 清理。
	deadline := time.Now().Add(2 * time.Second)
	for srv.gotEvents.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := srv.gotEvents.Load(); got != 2 {
		t.Fatalf("服务端收到 %d 条事件，期望 2", got)
	}
	deadline = time.Now().Add(2 * time.Second)
	for sp.Depth() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if sp.Depth() != 0 {
		t.Fatalf("spool 未按 ACK 清理，Depth=%d", sp.Depth())
	}
}

func TestNewBearerCredentialsRejectsEmptyToken(t *testing.T) {
	if _, err := NewBearerCredentials(""); err == nil {
		t.Fatal("空令牌应报错")
	}
	if _, err := NewBearerCredentials("  \n"); err == nil {
		t.Fatal("空白令牌应报错")
	}
}

func mustBearer(t *testing.T, token string) credentials.PerRPCCredentials {
	t.Helper()
	creds, err := NewBearerCredentials(token)
	if err != nil {
		t.Fatal(err)
	}
	return creds
}
