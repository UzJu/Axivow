// Package eventgen 生成确定性的合成 RuntimeEvent，供 soak、背压与批处理
// 测试使用。每个事件带唯一 event_id、单调 sequence、user/session 归属和
// 接近目标大小的 payload。
package eventgen

import (
	"bytes"
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// baseObservedAtUnixNano 是合成事件的固定时间基线，保证输出可复现。
const baseObservedAtUnixNano = int64(1_760_000_000_000_000_000)

// User 生成第 seed 个用户的第 n 条事件。size 是目标 proto.Size 上下界中心
// （允许 ±64 字节误差）；size<=0 时不填充 payload。
func User(seed, n, size int) *agentv1.RuntimeEvent {
	fields, _ := structpb.NewStruct(map[string]any{
		"user_id":    userID(seed),
		"session_id": sessionID(seed),
		"client_seq": float64(n),
	})
	ev := &agentv1.RuntimeEvent{
		EventId:             eventID(seed, n),
		Sequence:            uint64(n + 1),
		AgentProduct:        "claude-code",
		ProductVersion:      "2.0.0",
		AdapterVersion:      "testkit/1",
		Surface:             "cli",
		NativeEventName:     "PreToolUse",
		NativeSchemaVersion: "1",
		SessionId:           sessionID(seed),
		SessionRunId:        fmt.Sprintf("run-%06d", seed),
		SessionIdSource:     "synthetic",
		NativeSessionId:     sessionID(seed),
		OsUserId:            userID(seed),
		AgentInstanceId:     fmt.Sprintf("install-%06d", seed),
		NormalizedFields:    fields,
		ObservedAtUnixNano:  baseObservedAtUnixNano + int64(n)*int64(1_000_000_000),
	}
	padToSize(ev, size)
	return ev
}

// StreamN 返回一个有限事件流：每个用户各 perUser 条，按用户轮转发送，发送
// 完毕后关闭。
func StreamN(users, perUser int) <-chan *agentv1.RuntimeEvent {
	if users <= 0 {
		users = 1
	}
	ch := make(chan *agentv1.RuntimeEvent, 64)
	go func() {
		defer close(ch)
		for n := 0; n < perUser; n++ {
			for u := 0; u < users; u++ {
				ch <- User(u, n, 1024)
			}
		}
	}()
	return ch
}

// Stream 返回无限合成事件流（按用户轮转）。调用方必须自行停止消费；长期
// 使用请改用 StreamN 或在消费端丢弃。
func Stream(users int) <-chan *agentv1.RuntimeEvent {
	if users <= 0 {
		users = 1
	}
	ch := make(chan *agentv1.RuntimeEvent, 64)
	go func() {
		for n := 0; ; n++ {
			for u := 0; u < users; u++ {
				ch <- User(u, n, 1024)
			}
		}
	}()
	return ch
}

func eventID(seed, n int) string { return fmt.Sprintf("evt-%06d-%08d", seed, n) }
func userID(seed int) string     { return fmt.Sprintf("user-%04d", seed%100) }
func sessionID(seed int) string  { return fmt.Sprintf("session-%06d", seed) }

// padToSize 调整 NativePayloadJson，使 proto.Size 落在 size±64 内。
func padToSize(ev *agentv1.RuntimeEvent, size int) {
	if size <= 0 {
		return
	}
	pad := 0
	for i := 0; i < 16; i++ {
		ev.NativePayloadJson = bytes.Repeat([]byte{'x'}, pad)
		got := proto.Size(ev)
		if diff := size - got; diff >= -64 && diff <= 64 {
			return
		} else if diff < 0 {
			pad -= (-diff + 1) / 2 // 长度变短时按比例回退
			if pad < 0 {
				pad = 0
			}
		} else {
			pad += diff
		}
	}
}
