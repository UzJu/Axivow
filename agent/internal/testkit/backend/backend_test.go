package backend_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/UzJu/Axivow/agent/internal/testkit/backend"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func hello() *agentv1.AgentHello {
	return &agentv1.AgentHello{
		InstallationId:  "install-test",
		AgentVersion:    "test",
		Os:              "darwin",
		Architecture:    "arm64",
		ProtocolVersion: "v1",
	}
}

func batch(seqs ...uint64) *agentv1.RuntimeEventBatch {
	b := &agentv1.RuntimeEventBatch{BatchId: "batch-test"}
	for _, seq := range seqs {
		b.Events = append(b.Events, &agentv1.RuntimeEvent{
			EventId:  eventID(seq),
			Sequence: seq,
		})
	}
	return b
}

func eventID(seq uint64) string { return fmt.Sprintf("evt-%d", seq) }

type streamClient struct {
	stream agentv1.AgentControlService_ConnectClient
	cancel context.CancelFunc
}

func openStream(t *testing.T, conn *grpc.ClientConn) *streamClient {
	t.Helper()
	client := agentv1.NewAgentControlServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	stream, err := client.Connect(ctx)
	if err != nil {
		cancel()
		t.Fatalf("Connect: %v", err)
	}
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: hello()}}); err != nil {
		cancel()
		t.Fatalf("发送 Hello: %v", err)
	}
	msg, err := stream.Recv()
	if err != nil {
		cancel()
		t.Fatalf("接收 Welcome: %v", err)
	}
	if msg.GetWelcome() == nil {
		cancel()
		t.Fatalf("首个后端消息不是 Welcome: %v", msg)
	}
	return &streamClient{stream: stream, cancel: cancel}
}

func (s *streamClient) close() { s.cancel() }

func (s *streamClient) send(t *testing.T, b *agentv1.RuntimeEventBatch) {
	t.Helper()
	if err := s.stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Events{Events: b}}); err != nil {
		t.Fatalf("发送批次: %v", err)
	}
}

func (s *streamClient) recv(t *testing.T) (*agentv1.AgentAck, error) {
	t.Helper()
	msg, err := s.stream.Recv()
	if err != nil {
		return nil, err
	}
	return msg.GetAck(), nil
}

func TestBackendRejectsMissingBearer(t *testing.T) {
	b := backend.Start(t, backend.Behavior{RequireBearer: "tok"})
	conn := b.Dial(t)
	client := agentv1.NewAgentControlServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := client.Connect(ctx)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: hello()}})
	_, err = stream.Recv()
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("缺少 Bearer 应返回 Unauthenticated，实际 %v", err)
	}
}

func TestBackendAcceptsCorrectBearer(t *testing.T) {
	b := backend.Start(t, backend.Behavior{RequireBearer: "tok"})
	conn := b.Dial(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer tok")
	client := agentv1.NewAgentControlServiceClient(conn)
	stream, err := client.Connect(ctx)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: hello()}}); err != nil {
		t.Fatalf("发送 Hello: %v", err)
	}
	msg, err := stream.Recv()
	if err != nil || msg.GetWelcome() == nil {
		t.Fatalf("应收到 Welcome，实际 %v / %v", msg, err)
	}
}

func TestBackendAckModes(t *testing.T) {
	cases := []struct {
		name  string
		mode  backend.AckMode
		gap   uint64
		check func(t *testing.T, ack *agentv1.AgentAck)
		noAck bool
	}{
		{
			name: "MaxSeq",
			mode: backend.MaxSeq,
			check: func(t *testing.T, ack *agentv1.AgentAck) {
				if ack.GetAcknowledgedThroughSequence() != 3 {
					t.Fatalf("through = %d", ack.GetAcknowledgedThroughSequence())
				}
				if len(ack.GetAcceptedEventIds()) != 3 {
					t.Fatalf("accepted = %v", ack.GetAcceptedEventIds())
				}
			},
		},
		{
			name: "Contiguous",
			mode: backend.Contiguous,
			check: func(t *testing.T, ack *agentv1.AgentAck) {
				if ack.GetAcknowledgedThroughSequence() != 3 {
					t.Fatalf("through = %d", ack.GetAcknowledgedThroughSequence())
				}
			},
		},
		{name: "AckNone", mode: backend.AckNone, noAck: true},
		{
			name: "AckReject",
			mode: backend.AckReject,
			check: func(t *testing.T, ack *agentv1.AgentAck) {
				if len(ack.GetRejected()) == 0 {
					t.Fatal("Rejected 为空")
				}
				if ack.GetAcknowledgedThroughSequence() != 0 {
					t.Fatalf("拒绝时不应推进序号: %d", ack.GetAcknowledgedThroughSequence())
				}
			},
		},
		{
			name: "AckBeyondNext",
			mode: backend.AckBeyondNext,
			check: func(t *testing.T, ack *agentv1.AgentAck) {
				if ack.GetAcknowledgedThroughSequence() <= 3 {
					t.Fatalf("应 ACK 超出批次的序号: %d", ack.GetAcknowledgedThroughSequence())
				}
			},
		},
		{
			name: "MaxSeqWithGap",
			mode: backend.MaxSeqWithGap,
			gap:  2,
			check: func(t *testing.T, ack *agentv1.AgentAck) {
				if ack.GetAcknowledgedThroughSequence() != 3 {
					t.Fatalf("through = %d", ack.GetAcknowledgedThroughSequence())
				}
				for _, id := range ack.GetAcceptedEventIds() {
					if id == eventID(2) {
						t.Fatalf("gap 序号不应出现在 accepted: %v", ack.GetAcceptedEventIds())
					}
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := backend.Start(t, backend.Behavior{AckMode: tc.mode, GapSequence: tc.gap})
			conn := b.Dial(t)
			s := openStream(t, conn)
			defer s.close()
			s.send(t, batch(1, 2, 3))

			if tc.noAck {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				if err := b.WaitBatches(ctx, 1); err != nil {
					t.Fatalf("等待批次: %v", err)
				}
				if got := b.AcksSent(); got != 0 {
					t.Fatalf("AckNone 不应发送 ACK，实际 %d", got)
				}
				return
			}
			ack, err := s.recv(t)
			if err != nil {
				t.Fatalf("接收 ACK: %v", err)
			}
			if ack == nil {
				t.Fatal("收到非 ACK 消息")
			}
			tc.check(t, ack)
		})
	}
}

func TestBackendDisconnectAfterBatches(t *testing.T) {
	b := backend.Start(t, backend.Behavior{DisconnectAfterBatches: 2})
	conn := b.Dial(t)
	s := openStream(t, conn)
	defer s.close()

	s.send(t, batch(1))
	if _, err := s.recv(t); err != nil {
		t.Fatalf("第一个批次应收到 ACK: %v", err)
	}
	s.send(t, batch(2))
	_, err := s.recv(t)
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("第二个批次后应断开为 Unavailable，实际 %v", err)
	}
}

func TestBackendUnauthenticatedBehavior(t *testing.T) {
	b := backend.Start(t, backend.Behavior{Unauthenticated: true})
	conn := b.Dial(t)
	client := agentv1.NewAgentControlServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := client.Connect(ctx)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: hello()}})
	_, err = stream.Recv()
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("应返回 Unauthenticated，实际 %v", err)
	}
}
