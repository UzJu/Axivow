package agentgrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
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
			// PostgreSQL jsonb 不接受 \u0000；工具输出等事件字段可能携带 NUL。
			// 在写库边界把它替换为可见的 U+FFFD，避免整批事件被拒绝。
			normalized, _ = json.Marshal(sanitizeValue(e.NormalizedFields.AsMap()))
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
			NativePayload:   sanitizeJSONBytes(e.NativePayloadJson),
			ObservedAt:      time.Unix(0, e.ObservedAtUnixNano),
			NativeSessionID: nativeSessionID,
			OSUserID:        e.OsUserId,
			AgentInstanceID: e.AgentInstanceId,
			SessionIDSource: source,
			SessionRunID:    e.SessionRunId,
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

// sanitizeValue replaces NUL characters in decoded JSON values. PostgreSQL
// jsonb rejects the \u0000 escape even though it is valid JSON.
func sanitizeValue(value any) any {
	switch v := value.(type) {
	case string:
		if strings.ContainsRune(v, '\x00') {
			return strings.ReplaceAll(v, "\x00", "�")
		}
		return v
	case map[string]any:
		for key, child := range v {
			v[key] = sanitizeValue(child)
		}
		return v
	case []any:
		for i, child := range v {
			v[i] = sanitizeValue(child)
		}
		return v
	default:
		return value
	}
}

// sanitizeJSONBytes sanitizes a JSON document only when it contains a NUL
// escape, keeping the common path allocation-free.
func sanitizeJSONBytes(raw []byte) []byte {
	if len(raw) == 0 || !bytes.Contains(raw, []byte(`\u0000`)) {
		return raw
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return raw
	}
	out, err := json.Marshal(sanitizeValue(value))
	if err != nil {
		return raw
	}
	return out
}
