package backend_test

import (
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/UzJu/Axivow/agent/internal/testkit/backend"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/test/tools/fakebackend"
)

// readAckForBatch 用同一批次建立流并返回后端 ACK。
func readAckForBatch(t *testing.T, conn *grpc.ClientConn, b *agentv1.RuntimeEventBatch) *agentv1.AgentAck {
	t.Helper()
	s := openStream(t, conn)
	defer s.close()
	s.send(t, b)
	ack, err := s.recv(t)
	if err != nil {
		t.Fatalf("接收 ACK: %v", err)
	}
	if ack == nil {
		t.Fatal("收到非 ACK 消息")
	}
	return ack
}

// TestParityWithLegacyFakeBackend 保证 testkit Backend 的默认 MaxSeq ACK 与
// test/tools/fakebackend 的 buildAck 语义一致。Proto 变更导致 ACK 漂移时
// 该测试失败。
func TestParityWithLegacyFakeBackend(t *testing.T) {
	legacy, err := fakebackend.Start(fakebackend.Script{})
	if err != nil {
		t.Fatalf("启动 legacy fake backend: %v", err)
	}
	t.Cleanup(legacy.Close)
	legacyConn, err := legacy.Dial()
	if err != nil {
		t.Fatalf("legacy Dial: %v", err)
	}
	t.Cleanup(func() { _ = legacyConn.Close() })

	tk := backend.Start(t, backend.Behavior{AckMode: backend.MaxSeq})
	tkConn := tk.Dial(t)

	sample := batch(1, 2, 3)
	legacyAck := readAckForBatch(t, legacyConn, proto.Clone(sample).(*agentv1.RuntimeEventBatch))
	tkAck := readAckForBatch(t, tkConn, proto.Clone(sample).(*agentv1.RuntimeEventBatch))

	if !proto.Equal(legacyAck, tkAck) {
		t.Fatalf("ACK 语义漂移:\nlegacy=%v\ntestkit=%v", legacyAck, tkAck)
	}
	if legacyAck.GetAcknowledgedThroughSequence() != 3 {
		t.Fatalf("legacy ACK through = %d", legacyAck.GetAcknowledgedThroughSequence())
	}
	if len(legacyAck.GetAcceptedEventIds()) != 3 {
		t.Fatalf("legacy accepted = %v", legacyAck.GetAcceptedEventIds())
	}
}
