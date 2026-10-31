package agentgrpc

import (
	"context"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
)

type unauthenticatedStream struct {
	agentv1.AgentControlService_ConnectServer
}

func (unauthenticatedStream) Context() context.Context { return context.Background() }

func TestConnectRejectsMissingMTLSBeforeReadingFrames(t *testing.T) {
	// Embedded methods are intentionally nil: an unauthenticated stream must
	// be rejected before reading any client-controlled frame or querying storage.
	err := NewServer(nil, nil, nil, nil, nil, nil).Connect(unauthenticatedStream{})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated, got %v", err)
	}
}
