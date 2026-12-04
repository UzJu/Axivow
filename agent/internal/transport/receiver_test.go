package transport

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// greetingStreamServer 回 Welcome 后调用 afterWelcome 下发脚本帧，然后持续
// ACK 收到的事件。
type greetingStreamServer struct {
	agentv1.UnimplementedAgentControlServiceServer
	afterWelcome func(agentv1.AgentControlService_ConnectServer) error
	gotEvents    chan int
	eventSeen    chan struct{}
}

func (s *greetingStreamServer) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	}
	if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Welcome{
		Welcome: &agentv1.AgentWelcome{EndpointId: "ep-1"},
	}}); err != nil {
		return err
	}
	if s.afterWelcome != nil {
		if err := s.afterWelcome(stream); err != nil {
			return err
		}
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
		var max uint64
		for _, e := range batch.Events {
			if e.Sequence > max {
				max = e.Sequence
			}
		}
		if s.gotEvents != nil {
			select {
			case s.gotEvents <- len(batch.Events):
			default:
			}
		}
		if s.eventSeen != nil {
			select {
			case s.eventSeen <- struct{}{}:
			default:
			}
		}
		if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{
			Ack: &agentv1.AgentAck{AcknowledgedThroughSequence: max},
		}}); err != nil {
			return err
		}
	}
}

func TestSlowPolicyCallbackDoesNotBlockAck(t *testing.T) {
	srv := &greetingStreamServer{
		gotEvents: make(chan int, 16),
		afterWelcome: func(stream agentv1.AgentControlService_ConnectServer) error {
			return stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Policy{
				Policy: &agentv1.PolicySnapshot{PolicyVersion: "v2", PolicyYaml: []byte("kind: x"), Signature: []byte("sig")},
			}})
		},
	}
	conn := startServer(t, srv)
	sp := spool.NewSpool(100)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(20 * time.Millisecond)

	policyStarted := make(chan struct{})
	release := make(chan struct{})
	client.SetCallbacks(Callbacks{OnPolicy: func(ctx context.Context, version string, expires int64, yaml, sig []byte) error {
		close(policyStarted)
		select {
		case <-release: // 模拟 5s 重活；测试显式中断
		case <-ctx.Done():
		}
		return nil
	}})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go client.Start(ctx)
	for i := 0; i < 3; i++ {
		client.Enqueue(&agentv1.RuntimeEvent{EventId: "e", NativeEventName: "PreToolUse"})
	}
	go func() { _ = client.Run(ctx) }()

	select {
	case <-policyStarted:
	case <-time.After(time.Second):
		t.Fatal("策略回调未开始")
	}
	// 回调仍阻塞时，ACK 必须继续推进：服务端收到事件且 spool 清空。
	deadline := time.After(time.Second)
	for {
		select {
		case n := <-srv.gotEvents:
			if n != 3 {
				t.Fatalf("收到 %d 条事件，期望 3", n)
			}
			for sp.Stats().Depth != 0 {
				time.Sleep(5 * time.Millisecond)
			}
			close(release)
			return
		case <-deadline:
			t.Fatal("策略回调阻塞期间 ACK 停摆")
		}
	}
}

func TestCommandWorkerDedupesInFlightAndSurvivesQueueFull(t *testing.T) {
	srv := &greetingStreamServer{afterWelcome: func(stream agentv1.AgentControlService_ConnectServer) error {
		// 快速下发 100 条相同 CommandId 的命令 + 1 条不同的。
		for i := 0; i < 100; i++ {
			if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Command{
				Command: &agentv1.ControlCommand{CommandId: "dup", Nonce: "n", TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT, TargetId: "ep-1", Action: agentv1.ControlAction_CONTROL_ACTION_SCAN},
			}}); err != nil {
				return err
			}
		}
		return stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Command{
			Command: &agentv1.ControlCommand{CommandId: "other", Nonce: "n", TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT, TargetId: "ep-1", Action: agentv1.ControlAction_CONTROL_ACTION_SCAN},
		}})
	}}
	conn := startServer(t, srv)
	client := NewClient(slog.Default(), conn, spool.NewSpool(10), "inst-1", "0.1.0", "darwin", "arm64")
	release := make(chan struct{})
	var calls atomic.Int64
	client.SetCallbacks(Callbacks{OnCommand: func(cmd *agentv1.ControlCommand) *agentv1.ActionResult {
		calls.Add(1)
		<-release // 第一条命令执行期间，其余 99 条重复命令必须被吸收
		return &agentv1.ActionResult{ActionId: cmd.CommandId, CommandId: cmd.CommandId,
			Status: agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED, CompletedAtUnixNano: time.Now().UnixNano()}
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go client.Start(ctx)
	go func() { _ = client.Run(ctx) }()
	time.Sleep(200 * time.Millisecond)
	close(release)
	time.Sleep(200 * time.Millisecond)
	if got := calls.Load(); got != 2 {
		t.Fatalf("命令执行 %d 次，期望 2（dup 一次 + other 一次）", got)
	}
	if client.Stats().CommandDeduped == 0 {
		t.Fatal("未记录去重计数")
	}
}

func TestUpgradeOfferSingleFlight(t *testing.T) {
	offers := []*agentv1.UpgradeOffer{
		{JobId: "job-1", Version: "0.2.0"},
		{JobId: "job-1", Version: "0.2.0"},
		{JobId: "job-2", Version: "0.3.0"},
	}
	srv := &greetingStreamServer{afterWelcome: func(stream agentv1.AgentControlService_ConnectServer) error {
		for _, offer := range offers {
			if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_UpgradeOffer{
				UpgradeOffer: offer,
			}}); err != nil {
				return err
			}
		}
		return nil
	}}
	conn := startServer(t, srv)
	client := NewClient(slog.Default(), conn, spool.NewSpool(10), "inst-1", "0.1.0", "darwin", "arm64")
	release := make(chan struct{})
	var calls atomic.Int64
	client.SetCallbacks(Callbacks{OnUpgradeOffer: func(ctx context.Context, offer *agentv1.UpgradeOffer) *agentv1.UpgradeResult {
		calls.Add(1)
		<-release // 模拟下载中
		return &agentv1.UpgradeResult{JobId: offer.JobId, FromVersion: "0.1.0", ToVersion: offer.Version,
			Stage:   agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING,
			Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_UNSPECIFIED}
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go client.Start(ctx)
	go func() { _ = client.Run(ctx) }()
	time.Sleep(200 * time.Millisecond)
	close(release)
	time.Sleep(200 * time.Millisecond)

	if got := calls.Load(); got != 1 {
		t.Fatalf("升级回调执行 %d 次，期望 1（job-1 单飞）", got)
	}
	if client.Stats().UpgradeDeduped == 0 {
		t.Fatal("未记录重复 offer 的去重计数")
	}
	if client.Stats().UpgradeRejected != 0 {
		t.Fatal("重复 offer 不应再产生 FAILED/拒绝结果")
	}
}

// TestBusyUpgradeOfferDoesNotEmitFailedResult 断言忙时第二个 offer 只被忽略并
// 计数，不向 outbox 写入 OUTCOME_FAILED；在途升级的结果保持权威。
func TestBusyUpgradeOfferDoesNotEmitFailedResult(t *testing.T) {
	client := NewClient(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, spool.NewSpool(4), "inst", "v", "darwin", "arm64")
	offer := &agentv1.UpgradeOffer{JobId: "job-1", Version: "0.2.0"}
	client.dispatchUpgrade(offer)
	client.dispatchUpgrade(offer) // 队列/worker 忙：必须是 no-op + 计数
	if len(client.outbox) != 0 {
		t.Fatalf("忙时 offer 不应发送结果帧，outbox=%d", len(client.outbox))
	}
	if got := client.Stats().UpgradeDeduped; got != 1 {
		t.Fatalf("UpgradeDeduped=%d，期望 1", got)
	}
	if got := client.Stats().UpgradeRejected; got != 0 {
		t.Fatalf("UpgradeRejected=%d，期望 0", got)
	}
}

func TestAckOutOfRangeDoesNotBreakStream(t *testing.T) {
	srv := &greetingStreamServer{
		eventSeen: make(chan struct{}, 1),
		afterWelcome: func(stream agentv1.AgentControlService_ConnectServer) error {
			// 先发一个远超 nextSeq 的越界 ACK，再走正常事件流程。
			return stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{
				Ack: &agentv1.AgentAck{AcknowledgedThroughSequence: 1 << 40},
			}})
		},
	}
	conn := startServer(t, srv)
	sp := &readBatchQueue{}
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(20 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go client.Start(ctx)
	client.Enqueue(&agentv1.RuntimeEvent{EventId: "e", NativeEventName: "PreToolUse"})
	go func() { _ = client.Run(ctx) }()
	select {
	case <-srv.eventSeen:
	case <-time.After(time.Second):
		t.Fatal("越界 ACK 后流中断，未继续上报事件")
	}
}

func TestStopWaitsForInFlightCommand(t *testing.T) {
	client := NewClient(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, spool.NewSpool(10), "inst", "0.1.0", "darwin", "arm64")
	started := make(chan struct{})
	release := make(chan struct{})
	var finished atomic.Bool
	client.SetCallbacks(Callbacks{OnCommand: func(cmd *agentv1.ControlCommand) *agentv1.ActionResult {
		close(started)
		<-release
		finished.Store(true)
		return &agentv1.ActionResult{CommandId: cmd.CommandId, Status: agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED}
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.Start(ctx)
	client.dispatchCommand(&agentv1.ControlCommand{CommandId: "kill", Action: agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("命令 worker 未启动")
	}
	stopped := make(chan struct{})
	go func() {
		client.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("Stop 在 kill/uninstall 执行中返回：Run 退出后命令仍在执行")
	case <-time.After(100 * time.Millisecond):
	}
	if finished.Load() {
		t.Fatal("命令不应在释放前完成")
	}
	close(release)
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("命令结束后 Stop 仍未返回")
	}
	if !finished.Load() {
		t.Fatal("命令未完成即返回")
	}
}
