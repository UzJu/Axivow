package agentgrpc

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// sendQueue serializes writes to the gRPC stream. gRPC allows only one
// concurrent Send; both the receive loop (acks) and the periodic action pusher
// write to the same stream, so every write goes through this queue.
type sendQueue struct {
	stream  agentv1.AgentControlService_ConnectServer
	mu      sync.Mutex
	sendErr error
}

func (q *sendQueue) Send(msg *agentv1.BackendMessage) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.sendErr != nil {
		return q.sendErr
	}
	if err := q.stream.Send(msg); err != nil {
		q.sendErr = err
		return err
	}
	return nil
}

// Err returns the first send failure, if any.
func (q *sendQueue) Err() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.sendErr
}

func (s *Server) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	auth, ok := authContextFrom(stream.Context())
	if !ok {
		return status.Error(codes.Unauthenticated, "缺少 Agent Bearer 令牌")
	}
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	hello := first.GetHello()
	if hello == nil {
		return errors.New("Connect 首帧必须是 AgentHello")
	}
	// The first frame must claim the installation bound to the token.
	if hello.InstallationId != auth.Installation.InstallationID {
		return status.Error(codes.Unauthenticated, "Agent 安装身份不匹配")
	}
	inst := auth.Installation
	out := &sendQueue{stream: stream}
	if err := out.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Welcome{
			Welcome: &agentv1.AgentWelcome{EndpointId: inst.EndpointID, ServerTimeUnixNano: time.Now().UnixNano()},
		},
	}); err != nil {
		return err
	}
	// A restart into the new version reconnects with a fresh AgentHello, so the
	// first connection after an upgrade already confirms a restarted target
	// instead of waiting for the next heartbeat.
	s.verifyEndpointVersion(stream.Context(), inst, hello.AgentVersion)
	policyVersion, err := s.deliverPolicy(stream.Context(), out, inst)
	if err != nil {
		return err
	}
	if err := s.deliverPending(stream.Context(), out, inst, hello.Os, hello.Architecture); err != nil {
		return err
	}

	// New actions (including upgrades) can be queued while the stream is
	// established, and a policy revision can be published at any time. A
	// lightweight goroutine polls and pushes both; the stream context and this
	// defer stop it when the stream ends.
	pushCtx, stopPush := context.WithCancel(stream.Context())
	var pushWG sync.WaitGroup
	pushWG.Add(1)
	go func() {
		defer pushWG.Done()
		s.pushPending(pushCtx, out, inst, hello.Os, hello.Architecture, policyVersion)
	}()
	defer func() {
		stopPush()
		pushWG.Wait()
	}()

	// Identity was verified at connect time. Revalidate periodically instead
	// of on every frame: revocation takes effect within revocationCheckInterval
	// while the DB sees at most one lookup per interval per connection.
	lastRevocationCheck := time.Now()
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if sendErr := out.Err(); sendErr != nil {
			return sendErr
		}
		if time.Since(lastRevocationCheck) >= revocationCheckInterval {
			if _, err := s.inventory.GetAgentInstallationByToken(stream.Context(), auth.TokenHash); err != nil {
				return status.Error(codes.Unauthenticated, "Agent 令牌已撤销")
			}
			lastRevocationCheck = time.Now()
		}
		switch body := msg.GetBody().(type) {
		case *agentv1.AgentMessage_Heartbeat:
			if err := s.handleHeartbeat(stream.Context(), inst, hello, body.Heartbeat); err != nil {
				return err
			}
		case *agentv1.AgentMessage_Events:
			if err := s.handleEvents(stream.Context(), out, inst, hello, body.Events); err != nil {
				return err
			}
		case *agentv1.AgentMessage_Capabilities:
			if err := s.handleCapabilities(stream.Context(), inst, body.Capabilities); err != nil {
				return err
			}
		case *agentv1.AgentMessage_AssetSnapshot:
			// Invalid items are quarantined by the snapshot handler. Only
			// persistence failures leave the stream so the Agent can replay.
			if err := s.handleAssetSnapshot(stream.Context(), inst, body.AssetSnapshot); err != nil {
				return err
			}
		case *agentv1.AgentMessage_ActionResult:
			if err := s.handleActionResult(stream.Context(), inst, body.ActionResult); err != nil {
				return err
			}
		case *agentv1.AgentMessage_UpgradeResult:
			if err := s.handleUpgradeResult(stream.Context(), inst, body.UpgradeResult); err != nil {
				return err
			}
		case *agentv1.AgentMessage_EgressReport:
			if err := s.handleEgressReport(stream.Context(), inst, body.EgressReport); err != nil {
				return err
			}
		}
	}
}
