package agentgrpc

import (
	"context"
	"log/slog"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// captureRuntimeStore records ingested events so the transport mapping can be
// asserted without a database.
type captureRuntimeStore struct {
	runtime.Store
	events []runtime.Event
}

func (s *captureRuntimeStore) IngestEvents(_ context.Context, _ string, events []runtime.Event) (int, error) {
	s.events = append(s.events, events...)
	return len(events), nil
}

func TestHandleEventsPreservesNativeIDsAndUnknownSurface(t *testing.T) {
	store := &captureRuntimeStore{}
	srv := &Server{runtime: store, logger: slog.Default()}
	stream := &fakeStream{ctx: context.Background()}
	batch := &agentv1.RuntimeEventBatch{Events: []*agentv1.RuntimeEvent{
		{
			EventId:            "evt-1",
			Sequence:           7,
			AgentProduct:       "cursor",
			Surface:            "unknown",
			NativeEventName:    "preToolUse",
			NativeSessionId:    "conv-1",
			SessionIdSource:    "native",
			NativeAgentId:      "sub-1",
			NativeToolId:       "tool-1",
			ObservedAtUnixNano: 100,
		},
		{
			EventId:            "evt-2",
			Sequence:           8,
			AgentProduct:       "cursor",
			Surface:            "unknown",
			NativeEventName:    "stop",
			NativeSessionId:    "conv-1",
			SessionIdSource:    "native",
			ObservedAtUnixNano: 200,
		},
	}}

	err := srv.handleEvents(context.Background(), &sendQueue{stream: stream}, endpointInst(),
		&agentv1.AgentHello{InstallationId: "inst-1"}, batch)
	if err != nil {
		t.Fatalf("handleEvents: %v", err)
	}
	if len(store.events) != 2 {
		t.Fatalf("ingested events = %d，期望 2", len(store.events))
	}
	got := store.events[0]
	if got.NativeAgentID != "sub-1" || got.NativeToolID != "tool-1" {
		t.Fatalf("native ids = %q/%q，期望 sub-1/tool-1", got.NativeAgentID, got.NativeToolID)
	}
	if got.Surface != "unknown" {
		t.Fatalf("surface = %q，backend 不应拒绝或改写 unknown", got.Surface)
	}
	if got.AgentProduct != "cursor" || got.NativeEventName != "preToolUse" {
		t.Fatalf("product/event = %q/%q", got.AgentProduct, got.NativeEventName)
	}
	if store.events[1].NativeAgentID != "" || store.events[1].NativeToolID != "" {
		t.Fatalf("缺失的原生 ID 应保持为空: %+v", store.events[1])
	}

	frames := stream.sentFrames()
	if len(frames) != 1 || frames[0].GetAck() == nil {
		t.Fatalf("frames = %+v，期望一条 ACK", frames)
	}
	if got := frames[0].GetAck().GetAcknowledgedThroughSequence(); got != 8 {
		t.Fatalf("ack sequence = %d，期望 8", got)
	}
}
