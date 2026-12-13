package transport

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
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
	if err := client.Run(ctx); err != nil && !isDeadlineExit(err) {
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

// isDeadlineExit 判定 Run 因父 context 到期而退出。client.Run 在超时瞬间
// 可能与 gRPC 自身的 DeadlineExceeded 状态竞争，两者都属预期退出。
func isDeadlineExit(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	return status.Code(err) == codes.DeadlineExceeded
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

// streamRecorder 记录每个连接收到的帧序列（按流序号分组）。
type streamRecorder struct {
	agentv1.UnimplementedAgentControlServiceServer
	mu      sync.Mutex
	streams [][]string
	next    int
}

func (s *streamRecorder) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	s.mu.Lock()
	idx := s.next
	s.next++
	s.streams = append(s.streams, nil)
	s.mu.Unlock()

	msg, err := stream.Recv() // 首帧必须是 Hello
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.streams[idx] = append(s.streams[idx], "hello")
	s.mu.Unlock()
	if msg.GetHello() == nil {
		return errors.New("首帧不是 Hello")
	}
	if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Welcome{
		Welcome: &agentv1.AgentWelcome{EndpointId: "ep-1"},
	}}); err != nil {
		return err
	}
	// 流 0 收到 Welcome 后立即断开；后续流持续服务并回 ACK。
	if idx == 0 {
		return nil
	}
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		switch body := msg.GetBody().(type) {
		case *agentv1.AgentMessage_AssetSnapshot:
			s.mu.Lock()
			s.streams[idx] = append(s.streams[idx], "snapshot")
			s.mu.Unlock()
		case *agentv1.AgentMessage_Events:
			var max uint64
			for _, e := range body.Events.Events {
				if e.Sequence > max {
					max = e.Sequence
				}
			}
			s.mu.Lock()
			s.streams[idx] = append(s.streams[idx], "events")
			s.mu.Unlock()
			if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{
				Ack: &agentv1.AgentAck{AcknowledgedThroughSequence: max},
			}}); err != nil {
				return err
			}
		}
	}
}

func TestReconnectDoesNotReuseStaleVolatileFrames(t *testing.T) {
	srv := &streamRecorder{}
	conn := startServer(t, srv)
	sp := spool.NewSpool(100)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(20 * time.Millisecond)
	lead := &agentv1.AssetSnapshot{AgentProduct: "claude-code", ScanId: "scan-1"}
	client.SetCallbacks(Callbacks{OnConnect: func() { client.SendAssetSnapshot(lead) }})

	// 流建立前入队的易失帧：新流必须丢弃，只保留 OnConnect 重新入队的一份。
	client.SendAssetSnapshot(lead)
	client.SendAssetSnapshot(lead)

	ctx1, cancel1 := context.WithTimeout(context.Background(), 200*time.Millisecond)
	_ = client.Run(ctx1) // 流 0：Welcome 后服务端断开
	cancel1()

	// 断连期间再入队一帧，同样必须被新流丢弃。
	client.SendAssetSnapshot(lead)

	ctx2, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
	_ = client.Run(ctx2)
	cancel2()

	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.streams) < 2 {
		t.Fatalf("只观察到 %d 条流，期望 ≥2", len(srv.streams))
	}
	if got := srv.streams[1][0]; got != "hello" {
		t.Fatalf("第二条流首帧 = %q，期望 hello", got)
	}
	snapshots := 0
	events := 0
	for _, f := range srv.streams[1] {
		switch f {
		case "snapshot":
			snapshots++
		case "events":
			events++
		}
	}
	if snapshots != 1 {
		t.Fatalf("第二条流收到 %d 个快照，期望 1（仅 OnConnect 重发）", snapshots)
	}
	if events != 0 {
		t.Fatalf("第二条流收到 %d 个事件帧，期望 0（无可重放事件）", events)
	}
}

func TestBearerCredentialsFuncUsesLatestToken(t *testing.T) {
	token := "tok-1"
	creds, err := NewBearerCredentialsFunc(func() string { return token })
	if err != nil {
		t.Fatal(err)
	}
	md, err := creds.GetRequestMetadata(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if md["authorization"] != "Bearer tok-1" {
		t.Fatalf("metadata = %v", md)
	}
	token = "tok-2"
	md, _ = creds.GetRequestMetadata(context.Background())
	if md["authorization"] != "Bearer tok-2" {
		t.Fatalf("热更新后 metadata = %v", md)
	}
	if _, err := NewBearerCredentialsFunc(nil); err == nil {
		t.Fatal("nil token 函数应报错")
	}
}
