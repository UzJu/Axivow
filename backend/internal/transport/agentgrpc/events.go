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
			InstallationID:      hello.InstallationId,
			EndpointID:          inst.EndpointID,
			EventID:             e.EventId,
			Sequence:            int64(e.Sequence),
			AgentProduct:        e.AgentProduct,
			ProductVersion:      e.ProductVersion,
			AdapterVersion:      e.AdapterVersion,
			Surface:             e.Surface,
			NativeEventName:     e.NativeEventName,
			NativeSchemaVersion: e.NativeSchemaVersion,
			NormalizedJSON:      normalized,
			NativePayload:       sanitizeJSONBytes(e.NativePayloadJson),
			ObservedAt:          time.Unix(0, e.ObservedAtUnixNano),
			NativeSessionID:     nativeSessionID,
			NativeAgentID:       e.NativeAgentId,
			NativeToolID:        e.NativeToolId,
			OSUserID:            e.OsUserId,
			AgentInstanceID:     e.AgentInstanceId,
			SessionIDSource:     source,
			SessionRunID:        e.SessionRunId,
			FieldCoverage:       fieldCoverageJSON(e.FieldCoverage),
			AssetID:             e.AssetId,
			AssetVersionID:      e.AssetVersionId,
			AssetLinkSource:     e.AssetLinkSource,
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

// fieldCoverageJSON converts the proto coverage list into the JSON array stored
// in runtime_events.field_coverage. A marshal failure yields nil so a single bad
// coverage list never rejects the whole event batch.
func fieldCoverageJSON(coverage []*agentv1.FieldCoverage) []byte {
	if len(coverage) == 0 {
		return nil
	}
	type entry struct {
		FieldPath string `json:"field_path"`
		State     string `json:"state"`
		Reason    string `json:"reason"`
	}
	entries := make([]entry, 0, len(coverage))
	for _, c := range coverage {
		if c == nil {
			continue
		}
		entries = append(entries, entry{
			FieldPath: c.GetFieldPath(),
			State:     fieldCoverageState(c.GetState()),
			Reason:    c.GetReason(),
		})
	}
	if len(entries) == 0 {
		return nil
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return nil
	}
	return raw
}

// fieldCoverageState maps the proto enum onto the shared event schema's
// lowercase values (api/events/v1/runtime-event.schema.json and
// api/openapi/axivow.yaml). Unspecified or unknown states map to "unknown":
// absence of a declaration must never be read as "checked and safe".
func fieldCoverageState(state agentv1.FieldCoverageState) string {
	switch state {
	case agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_OBSERVED:
		return "observed"
	case agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_OBSERVED:
		return "not_observed"
	case agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_COLLECTED:
		return "not_collected"
	default:
		return "unknown"
	}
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
