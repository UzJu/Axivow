package transport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// startServer 启动一个 bufconn gRPC 服务并返回客户端连接。
func startServer(t *testing.T, srv agentv1.AgentControlServiceServer) *grpc.ClientConn {
	t.Helper()
	gs := grpc.NewServer()
	agentv1.RegisterAgentControlServiceServer(gs, srv)
	lis := bufconn.Listen(1 << 20)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// serialGuardedStream 记录同一流的并发 Send；任何并发都置 violated。
type serialGuardedStream struct {
	agentv1.AgentControlService_ConnectClient
	inSend   atomic.Int32
	violated atomic.Bool
}

func (s *serialGuardedStream) Send(m *agentv1.AgentMessage) error {
	if s.inSend.Add(1) != 1 {
		s.violated.Store(true)
	}
	defer s.inSend.Add(-1)
	time.Sleep(200 * time.Microsecond) // 放大竞争窗口，-race 下更易暴露
	return s.AgentControlService_ConnectClient.Send(m)
}

// floodServer 在每条入站消息后下发命令并回 ACK，制造 recv/send 双向压力。
type floodServer struct {
	agentv1.UnimplementedAgentControlServiceServer
	gotEvents atomic.Int64
}

func (s *floodServer) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	if _, err := stream.Recv(); err != nil { // Hello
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
		if batch := msg.GetEvents(); batch != nil {
			s.gotEvents.Add(int64(len(batch.Events)))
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
		if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Command{
			Command: &agentv1.ControlCommand{
				CommandId:  "cmd-flood",
				Nonce:      "n",
				TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
				TargetId:   "ep-1",
				Action:     agentv1.ControlAction_CONTROL_ACTION_SCAN,
			},
		}}); err != nil {
			return err
		}
	}
}

func TestSingleSenderUnderConcurrentPressure(t *testing.T) {
	srv := &floodServer{}
	conn := startServer(t, srv)
	sp := spool.NewSpool(1000)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")

	var guard atomic.Pointer[serialGuardedStream]
	client.newStream = func(ctx context.Context) (agentv1.AgentControlService_ConnectClient, error) {
		raw, err := agentv1.NewAgentControlServiceClient(conn).Connect(ctx)
		if err != nil {
			return nil, err
		}
		g := &serialGuardedStream{AgentControlService_ConnectClient: raw}
		guard.Store(g)
		return g, nil
	}
	client.SetHeartbeatInterval(10 * time.Millisecond)
	client.SetCallbacks(Callbacks{OnCommand: func(cmd *agentv1.ControlCommand) *agentv1.ActionResult {
		return &agentv1.ActionResult{
			ActionId:            cmd.CommandId,
			CommandId:           cmd.CommandId,
			Status:              agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED,
			CompletedAtUnixNano: time.Now().UnixNano(),
		}
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	go func() {
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				client.Enqueue(&agentv1.RuntimeEvent{EventId: "e", NativeEventName: "PreToolUse"})
			}
		}
	}()
	_ = client.Run(ctx)
	if g := guard.Load(); g == nil {
		t.Fatal("未建立流")
	} else if g.violated.Load() {
		t.Fatal("检测到同一流上的并发 Send（契约违规）")
	}
	if srv.gotEvents.Load() == 0 {
		t.Fatal("服务端未收到事件，测试未形成压力")
	}
}

func TestBacklogDrainsWithinTarget(t *testing.T) {
	srv := &floodServer{}
	conn := startServer(t, srv)
	sp := spool.NewSpool(20000)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(50 * time.Millisecond)
	for i := 0; i < 10000; i++ {
		client.Enqueue(&agentv1.RuntimeEvent{EventId: "evt", NativeEventName: "PreToolUse"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go client.Run(ctx) //nolint:errcheck // 仅关心排空
	deadline := time.Now().Add(2 * time.Second)
	for sp.Stats().Depth > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if depth := sp.Stats().Depth; depth != 0 {
		t.Fatalf("积压未在 2s 内排空，Depth=%d", depth)
	}
	deadline = time.Now().Add(2 * time.Second)
	for srv.gotEvents.Load() < 10000 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := srv.gotEvents.Load(); got != 10000 {
		t.Fatalf("服务端收到 %d 条事件，期望 10000", got)
	}
}

// noAckServer 回 Welcome 后既不回 ACK 也不再发送任何帧：模拟“能发不能收”的半开连接。
type noAckServer struct {
	agentv1.UnimplementedAgentControlServiceServer
}

func (s *noAckServer) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	}
	if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Welcome{
		Welcome: &agentv1.AgentWelcome{EndpointId: "ep-1"},
	}}); err != nil {
		return err
	}
	for {
		if _, err := stream.Recv(); err != nil {
			return err
		}
	}
}

func TestStreamStalledWithoutAckTriggersReconnect(t *testing.T) {
	conn := startServer(t, &noAckServer{})
	sp := spool.NewSpool(100)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(100 * time.Millisecond)
	for i := 0; i < 3; i++ {
		client.Enqueue(&agentv1.RuntimeEvent{EventId: "e", NativeEventName: "PreToolUse"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	err := client.Run(ctx)
	elapsed := time.Since(start)
	if !errors.Is(err, ErrStreamStalled) {
		t.Fatalf("Run 返回 %v，期望 ErrStreamStalled", err)
	}
	if elapsed > 450*time.Millisecond {
		t.Fatalf("停滞检测耗时 %v，超过 3 个心跳周期（300ms + 裕量）", elapsed)
	}
}

// capServer 记录能力报告帧。
type capServer struct {
	agentv1.UnimplementedAgentControlServiceServer
	gotCapability chan struct{}
}

func (s *capServer) Connect(stream agentv1.AgentControlService_ConnectServer) error {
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
		if msg.GetCapabilities() != nil {
			select {
			case s.gotCapability <- struct{}{}:
			default:
			}
		}
	}
}

func TestSendCapabilitiesMidStream(t *testing.T) {
	srv := &capServer{gotCapability: make(chan struct{}, 1)}
	conn := startServer(t, srv)
	client := NewClient(slog.Default(), conn, spool.NewSpool(10), "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(20 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go client.Start(ctx)
	go func() { _ = client.Run(ctx) }()
	time.Sleep(50 * time.Millisecond)
	client.SendCapabilities([]*agentv1.AgentCapability{{Capability: "hook:observe", State: agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED}})
	select {
	case <-srv.gotCapability:
	case <-time.After(time.Second):
		t.Fatal("中途能力上报未送达")
	}
}

// slowRecordingStream 记录事件帧并给每次 Send 加延迟，确保 outbox 始终保持非空。
type slowRecordingStream struct {
	grpc.ClientStream
	mu     sync.Mutex
	events int
	delay  time.Duration
}

func (s *slowRecordingStream) Send(msg *agentv1.AgentMessage) error {
	if batch := msg.GetEvents(); batch != nil {
		s.mu.Lock()
		s.events += len(batch.Events)
		s.mu.Unlock()
	}
	time.Sleep(s.delay)
	return nil
}

func (s *slowRecordingStream) Recv() (*agentv1.BackendMessage, error) { return nil, io.EOF }

func (s *slowRecordingStream) eventCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events
}

// 持续控制帧（outbox 常满）时，事件 flush 不能被饿死：每 outboxBurst 个控制
// 帧后必须处理一次 wake，否则事件上报会被无限推迟并触发看门狗重连。
func TestSendLoopFlushesEventsWhileOutboxBusy(t *testing.T) {
	sp := largeEventQueue(t, 3, 64)
	c := &Client{
		spool:     sp,
		logger:    slog.Default(),
		wake:      make(chan struct{}, 1),
		outbox:    make(chan *agentv1.AgentMessage, outboxCapacity),
		heartbeat: 50 * time.Millisecond,
	}
	stream := &slowRecordingStream{delay: 200 * time.Microsecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	producerDone := make(chan struct{})
	go func() {
		defer close(producerDone)
		for {
			select {
			case c.outbox <- &agentv1.AgentMessage{Body: &agentv1.AgentMessage_EgressReport{EgressReport: &agentv1.EgressReport{}}}:
			case <-ctx.Done():
				return
			}
		}
	}()
	c.signal()
	loopDone := make(chan error, 1)
	go func() { loopDone <- c.sendLoop(ctx, &streamRun{stream: stream}, 0) }()

	deadline := time.Now().Add(time.Second)
	for stream.eventCount() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := stream.eventCount(); got < 3 {
		t.Fatalf("outbox 持续非空时事件被饿死：只发出 %d 条", got)
	}
	cancel()
	select {
	case <-loopDone:
	case <-time.After(time.Second):
		t.Fatal("sendLoop 未退出")
	}
	<-producerDone
}

func TestPurgeKeepsControlResultFrames(t *testing.T) {
	c := NewClient(slog.Default(), nil, spool.NewSpool(10), "inst", "0.1.0", "darwin", "arm64")
	c.SendAssetSnapshot(&agentv1.AssetSnapshot{ScanId: "s"})
	c.SendCapabilities(nil)
	_ = c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_ActionResult{ActionResult: &agentv1.ActionResult{CommandId: "c"}}})
	_ = c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: &agentv1.UpgradeResult{JobId: "j"}}})

	dropped := c.purgeVolatileOutbox()
	if dropped != 2 {
		t.Fatalf("purge 丢弃 %d 帧，期望 2 个易失帧", dropped)
	}
	var kinds []string
	for {
		select {
		case msg := <-c.outbox:
			kinds = append(kinds, frameKind(msg))
			continue
		default:
		}
		break
	}
	if len(kinds) != 2 || kinds[0] != "action_result" || kinds[1] != "upgrade_result" {
		t.Fatalf("purge 后保留帧 = %v，期望 [action_result upgrade_result]", kinds)
	}
	if st := c.Stats(); st.ControlDropped != 0 {
		t.Fatalf("ControlDropped = %d，期望 0", st.ControlDropped)
	}
}

func TestRequeueKeptCountsUnretainedControlFrame(t *testing.T) {
	c := NewClient(slog.Default(), nil, spool.NewSpool(10), "inst", "0.1.0", "darwin", "arm64")
	for i := 0; i < outboxCapacity; i++ {
		c.outbox <- &agentv1.AgentMessage{Body: &agentv1.AgentMessage_EgressReport{EgressReport: &agentv1.EgressReport{}}}
	}
	control := &agentv1.AgentMessage{Body: &agentv1.AgentMessage_ActionResult{ActionResult: &agentv1.ActionResult{CommandId: "c"}}}
	volatile := &agentv1.AgentMessage{Body: &agentv1.AgentMessage_AssetSnapshot{AssetSnapshot: &agentv1.AssetSnapshot{ScanId: "s"}}}
	if dropped := c.requeueKept([]*agentv1.AgentMessage{control, volatile}); dropped != 2 {
		t.Fatalf("dropped = %d，期望 2", dropped)
	}
	st := c.Stats()
	if st.ControlDropped != 1 {
		t.Fatalf("ControlDropped = %d，期望 1（控制结果帧不得静默丢失）", st.ControlDropped)
	}
	if st.OutboxDropped != 1 {
		t.Fatalf("OutboxDropped = %d，期望 1", st.OutboxDropped)
	}
}
