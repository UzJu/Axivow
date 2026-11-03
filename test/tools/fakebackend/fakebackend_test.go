package fakebackend

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const testTimeout = 5 * time.Second

// startServer 启动 fake backend 并注册清理。
func startServer(t *testing.T, script Script) *Server {
	t.Helper()
	s, err := Start(script)
	if err != nil {
		t.Fatalf("启动 fake backend 失败：%v", err)
	}
	t.Cleanup(s.Close)
	return s
}

// openStream 建立一条带超时的 Connect 流。
func openStream(t *testing.T, s *Server) (agentv1.AgentControlServiceClient, grpc.BidiStreamingClient[agentv1.AgentMessage, agentv1.BackendMessage]) {
	t.Helper()
	conn, err := s.Dial()
	if err != nil {
		t.Fatalf("Dial 失败：%v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := agentv1.NewAgentControlServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	t.Cleanup(cancel)
	stream, err := client.Connect(ctx)
	if err != nil {
		t.Fatalf("Connect 失败：%v", err)
	}
	return client, stream
}

func recv(t *testing.T, stream grpc.BidiStreamingClient[agentv1.AgentMessage, agentv1.BackendMessage]) *agentv1.BackendMessage {
	t.Helper()
	msg, err := stream.Recv()
	if err != nil {
		t.Fatalf("接收 BackendMessage 失败：%v", err)
	}
	return msg
}

func sendHello(t *testing.T, stream grpc.BidiStreamingClient[agentv1.AgentMessage, agentv1.BackendMessage], installationID string) {
	t.Helper()
	err := stream.Send(&agentv1.AgentMessage{
		Body: &agentv1.AgentMessage_Hello{Hello: &agentv1.AgentHello{
			InstallationId:  installationID,
			AgentVersion:    "0.0.0-test",
			Os:              "darwin",
			Architecture:    "arm64",
			ProtocolVersion: "v1",
		}},
	})
	if err != nil {
		t.Fatalf("发送 AgentHello 失败：%v", err)
	}
}

func sendEvents(t *testing.T, stream grpc.BidiStreamingClient[agentv1.AgentMessage, agentv1.BackendMessage], batch *agentv1.RuntimeEventBatch) {
	t.Helper()
	if err := stream.Send(&agentv1.AgentMessage{
		Body: &agentv1.AgentMessage_Events{Events: batch},
	}); err != nil {
		t.Fatalf("发送 RuntimeEventBatch 失败：%v", err)
	}
}

func testBatch(batchID string, sequences ...uint64) *agentv1.RuntimeEventBatch {
	batch := &agentv1.RuntimeEventBatch{BatchId: batchID}
	for _, seq := range sequences {
		batch.Events = append(batch.Events, &agentv1.RuntimeEvent{
			EventId:  fmt.Sprintf("event-%d", seq),
			Sequence: seq,
		})
	}
	return batch
}

// TestHelloEventAckAndHeartbeat 覆盖主链路：Hello 得到 Welcome，事件批次得到 ACK，
// 心跳不影响记录。
func TestHelloEventAckAndHeartbeat(t *testing.T) {
	s := startServer(t, Script{})
	_, stream := openStream(t, s)

	sendHello(t, stream, "inst-1")
	welcome := recv(t, stream)
	if welcome.GetWelcome() == nil {
		t.Fatalf("期望 Welcome，收到 %T", welcome.Body)
	}
	if got := welcome.GetWelcome().GetEndpointId(); got != "fake-endpoint" {
		t.Fatalf("默认 Welcome.EndpointId = %q，期望 %q", got, "fake-endpoint")
	}

	sendEvents(t, stream, testBatch("batch-1", 1, 2))
	ack := recv(t, stream).GetAck()
	if ack == nil {
		t.Fatal("期望 AgentAck")
	}
	if got := len(ack.GetAcceptedEventIds()); got != 2 {
		t.Fatalf("AcceptedEventIds 数量 = %d，期望 2", got)
	}
	if got := ack.GetAcknowledgedThroughSequence(); got != 2 {
		t.Fatalf("AcknowledgedThroughSequence = %d，期望 2", got)
	}
	if got := ack.GetRejected(); len(got) != 0 {
		t.Fatalf("期望无拒绝项，收到 %d 项", len(got))
	}

	if err := stream.Send(&agentv1.AgentMessage{
		Body: &agentv1.AgentMessage_Heartbeat{Heartbeat: &agentv1.AgentHeartbeat{
			ObservedAtUnixNano: time.Now().UnixNano(),
		}},
	}); err != nil {
		t.Fatalf("发送 AgentHeartbeat 失败：%v", err)
	}

	hellos := s.Hellos()
	if len(hellos) != 1 || hellos[0].GetInstallationId() != "inst-1" {
		t.Fatalf("Hellos() = %v，期望 1 条 inst-1", hellos)
	}
	events := s.Events()
	if len(events) != 1 || events[0].GetBatchId() != "batch-1" || len(events[0].GetEvents()) != 2 {
		t.Fatalf("Events() = %v，期望 1 个包含 2 条事件的 batch-1", events)
	}
	if got := s.AcksSent(); got != 1 {
		t.Fatalf("AcksSent() = %d，期望 1", got)
	}
}

// TestRejectAck 覆盖拒绝路径：拒绝项通过 AgentAck.Rejected 下发，不计入成功 ACK。
func TestRejectAck(t *testing.T) {
	rejection := &agentv1.AckRejection{EventId: "event-1", Reason: "schema invalid"}
	s := startServer(t, Script{RejectAck: rejection})
	_, stream := openStream(t, s)

	sendHello(t, stream, "inst-2")
	if recv(t, stream).GetWelcome() == nil {
		t.Fatal("期望 Welcome")
	}

	sendEvents(t, stream, testBatch("batch-r", 1))
	ack := recv(t, stream).GetAck()
	if ack == nil {
		t.Fatal("期望携带拒绝项的 AgentAck")
	}
	if got := len(ack.GetAcceptedEventIds()); got != 0 {
		t.Fatalf("拒绝时不应接受事件，AcceptedEventIds 数量 = %d", got)
	}
	rejected := ack.GetRejected()
	if len(rejected) != 1 {
		t.Fatalf("Rejected 数量 = %d，期望 1", len(rejected))
	}
	if rejected[0].GetEventId() != "event-1" || rejected[0].GetReason() != "schema invalid" {
		t.Fatalf("Rejected[0] = %v，与脚本不一致", rejected[0])
	}

	if got := len(s.Events()); got != 1 {
		t.Fatalf("拒绝的批次也应被记录，Events() 数量 = %d", got)
	}
	if got := s.AcksSent(); got != 0 {
		t.Fatalf("拒绝不应计入 AcksSent()，实际 = %d", got)
	}
}

// TestPolicySnapshotAfterWelcome 校验 Welcome 之后按脚本发送策略快照。
func TestPolicySnapshotAfterWelcome(t *testing.T) {
	policy := &agentv1.PolicySnapshot{
		PolicyVersion: "v9",
		Revision:      "v9",
		PolicyYaml:    []byte("apiVersion: axivow/v1\n"),
	}
	s := startServer(t, Script{PolicySnapshot: policy})
	_, stream := openStream(t, s)

	sendHello(t, stream, "inst-3")
	if recv(t, stream).GetWelcome() == nil {
		t.Fatal("期望 Welcome")
	}
	got := recv(t, stream).GetPolicy()
	if got == nil {
		t.Fatal("期望 PolicySnapshot")
	}
	if got.GetPolicyVersion() != "v9" || string(got.GetPolicyYaml()) != "apiVersion: axivow/v1\n" {
		t.Fatalf("PolicySnapshot = %v，与脚本不一致", got)
	}
}

// TestConcurrentConnections 校验多条连接并发处理时记录与计数正确。
func TestConcurrentConnections(t *testing.T) {
	s := startServer(t, Script{})

	const connections = 4
	var wg sync.WaitGroup
	errs := make(chan error, connections)
	for i := 0; i < connections; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- runConnection(s, i)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	if got := len(s.Hellos()); got != connections {
		t.Fatalf("Hellos() 数量 = %d，期望 %d", got, connections)
	}
	if got := len(s.Events()); got != connections {
		t.Fatalf("Events() 数量 = %d，期望 %d", got, connections)
	}
	if got := s.AcksSent(); got != connections {
		t.Fatalf("AcksSent() = %d，期望 %d", got, connections)
	}
}

// runConnection 在独立 goroutine 中完成一次 Hello + 事件 + ACK 往返。
func runConnection(s *Server, index int) error {
	conn, err := s.Dial()
	if err != nil {
		return fmt.Errorf("连接 %d Dial 失败：%w", index, err)
	}
	defer conn.Close()
	client := agentv1.NewAgentControlServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	stream, err := client.Connect(ctx)
	if err != nil {
		return fmt.Errorf("连接 %d Connect 失败：%w", index, err)
	}
	if err := stream.Send(&agentv1.AgentMessage{
		Body: &agentv1.AgentMessage_Hello{Hello: &agentv1.AgentHello{
			InstallationId: fmt.Sprintf("inst-%d", index),
		}},
	}); err != nil {
		return fmt.Errorf("连接 %d 发送 Hello 失败：%w", index, err)
	}
	msg, err := stream.Recv()
	if err != nil {
		return fmt.Errorf("连接 %d 接收 Welcome 失败：%w", index, err)
	}
	if msg.GetWelcome() == nil {
		return fmt.Errorf("连接 %d 期望 Welcome，收到 %T", index, msg.Body)
	}
	if err := stream.Send(&agentv1.AgentMessage{
		Body: &agentv1.AgentMessage_Events{Events: testBatch(fmt.Sprintf("batch-%d", index), uint64(index+1))},
	}); err != nil {
		return fmt.Errorf("连接 %d 发送事件失败：%w", index, err)
	}
	msg, err = stream.Recv()
	if err != nil {
		return fmt.Errorf("连接 %d 接收 ACK 失败：%w", index, err)
	}
	if msg.GetAck() == nil {
		return fmt.Errorf("连接 %d 期望 ACK，收到 %T", index, msg.Body)
	}
	return nil
}
