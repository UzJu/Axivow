package agentgrpc

import (
	"context"
	"encoding/json"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func (s *Server) handleEvents(ctx context.Context, out *sendQueue, inst inventory.AgentInstallation, hello *agentv1.AgentHello, batch *agentv1.RuntimeEventBatch) error {
	events := make([]runtime.Event, 0, len(batch.Events))
	var maxSeq uint64
	for _, e := range batch.Events {
		var normalized []byte
		if e.NormalizedFields != nil {
			normalized, _ = json.Marshal(e.NormalizedFields.AsMap())
		}
		nativeSessionID := e.NativeSessionId
		source := e.SessionIdSource
		if nativeSessionID == "" {
			nativeSessionID = e.SessionId
			source = "synthetic"
		}
		events = append(events, runtime.Event{
			InstallationID:  hello.InstallationId,
			EndpointID:      inst.EndpointID,
			EventID:         e.EventId,
			Sequence:        int64(e.Sequence),
			AgentProduct:    e.AgentProduct,
			Surface:         e.Surface,
			NativeEventName: e.NativeEventName,
			NormalizedJSON:  normalized,
			NativePayload:   e.NativePayloadJson,
			ObservedAt:      time.Unix(0, e.ObservedAtUnixNano),
			NativeSessionID: nativeSessionID,
			OSUserID:        e.OsUserId,
			AgentInstanceID: e.AgentInstanceId,
			SessionIDSource: source,
			SessionRunID:    e.SessionRunId,
			NativeAgentID:   e.NativeAgentId,
			NativeToolID:    e.NativeToolId,
		})
		if e.Sequence > maxSeq {
			maxSeq = e.Sequence
		}
	}
	if _, err := s.runtime.IngestEvents(ctx, inst.OrganizationID, events); err != nil {
		return err
	}
	ack := &agentv1.AgentAck{AcknowledgedThroughSequence: maxSeq}
	for _, e := range batch.Events {
		ack.AcceptedEventIds = append(ack.AcceptedEventIds, e.EventId)
	}
	return out.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{Ack: ack}})
}
