package agentv1

import (
	"testing"

	"google.golang.org/protobuf/proto"
)

// TestBackendMessageCarriesHeartbeatAck 锁定心跳回执的 wire 契约：
// Backend 每条心跳回一帧，Agent 用任意入站帧刷新看门狗时钟。
func TestBackendMessageCarriesHeartbeatAck(t *testing.T) {
	in := &BackendMessage{
		Body: &BackendMessage_HeartbeatAck{HeartbeatAck: &AgentHeartbeatAck{
			ObservedAtUnixNano: 111,
			ServerTimeUnixNano: 222,
		}},
	}
	raw, err := proto.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out BackendMessage
	if err := proto.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	ack := out.GetHeartbeatAck()
	if ack == nil {
		t.Fatal("反序列化后缺少 HeartbeatAck")
	}
	if ack.GetObservedAtUnixNano() != 111 || ack.GetServerTimeUnixNano() != 222 {
		t.Fatalf("心跳回执字段不匹配：%+v", ack)
	}
}
