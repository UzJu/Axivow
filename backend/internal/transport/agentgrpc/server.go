// Package agentgrpc 承载 Agent gRPC 控制流服务端：AgentControlService.Connect 双向流。
package agentgrpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Server 实现 AgentControlService。身份由部署的 mTLS 终止点保证，这里按
// installation_id 解析归属。
type Server struct {
	agentv1.UnimplementedAgentControlServiceServer
	logger    *slog.Logger
	inventory inventory.Store
	runtime   runtime.Store
}

func NewServer(logger *slog.Logger, inv inventory.Store, rt runtime.Store) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{logger: logger, inventory: inv, runtime: rt}
}

func (s *Server) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	hello := first.GetHello()
	if hello == nil {
		return errors.New("Connect 首帧必须是 AgentHello")
	}
	inst, err := s.inventory.GetAgentInstallation(stream.Context(), hello.InstallationId)
	if err != nil {
		return errors.New("未识别的 installation_id")
	}
	if err := stream.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Welcome{
			Welcome: &agentv1.AgentWelcome{EndpointId: inst.EndpointID, ServerTimeUnixNano: time.Now().UnixNano()},
		},
	}); err != nil {
		return err
	}

	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch body := msg.GetBody().(type) {
		case *agentv1.AgentMessage_Heartbeat:
			if err := s.handleHeartbeat(stream.Context(), inst, hello, body.Heartbeat); err != nil {
				return err
			}
		case *agentv1.AgentMessage_Events:
			if err := s.handleEvents(stream, inst, hello, body.Events); err != nil {
				return err
			}
		}
	}
}

func (s *Server) handleHeartbeat(ctx context.Context, inst inventory.AgentInstallation, hello *agentv1.AgentHello, hb *agentv1.AgentHeartbeat) error {
	return s.inventory.TouchEndpoint(ctx, inst.OrganizationID, inst.EndpointID, inventory.EndpointOnline, hello.AgentVersion)
}

func (s *Server) handleEvents(stream agentv1.AgentControlService_ConnectServer, inst inventory.AgentInstallation, hello *agentv1.AgentHello, batch *agentv1.RuntimeEventBatch) error {
	events := make([]runtime.Event, 0, len(batch.Events))
	var maxSeq uint64
	for _, e := range batch.Events {
		var normalized, native []byte
		if e.NormalizedFields != nil {
			normalized, _ = json.Marshal(e.NormalizedFields.AsMap())
		}
		native = e.NativePayloadJson
		events = append(events, runtime.Event{
			InstallationID:  hello.InstallationId,
			EndpointID:      inst.EndpointID,
			EventID:         e.EventId,
			Sequence:        int64(e.Sequence),
			AgentProduct:    e.AgentProduct,
			Surface:         e.Surface,
			NativeEventName: e.NativeEventName,
			NormalizedJSON:  normalized,
			NativePayload:   native,
			ObservedAt:      time.Unix(0, e.ObservedAtUnixNano),
		})
		if e.Sequence > maxSeq {
			maxSeq = e.Sequence
		}
	}
	if _, err := s.runtime.IngestEvents(stream.Context(), inst.OrganizationID, events); err != nil {
		return err
	}
	ack := &agentv1.AgentAck{AcknowledgedThroughSequence: maxSeq}
	for _, e := range batch.Events {
		ack.AcceptedEventIds = append(ack.AcceptedEventIds, e.EventId)
	}
	return stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{Ack: ack}})
}
