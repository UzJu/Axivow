package agentgrpc

import (
	"context"
	"io"
	"sync"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// tokenStore overrides only the token lookup; the embedded nil interface is
// never called by these tests.
type tokenStore struct {
	inventory.Store
	inst     inventory.AgentInstallation
	err      error
	lastHash string
}

func (s *tokenStore) GetAgentInstallationByToken(_ context.Context, tokenHash string) (inventory.AgentInstallation, error) {
	s.lastHash = tokenHash
	if s.err != nil {
		return inventory.AgentInstallation{}, s.err
	}
	return s.inst, nil
}

// fakeStream records frames exchanged over the control stream.
type fakeStream struct {
	agentv1.AgentControlService_ConnectServer
	ctx       context.Context
	incoming  []*agentv1.AgentMessage
	recvCalls int
	mu        sync.Mutex
	sent      []*agentv1.BackendMessage
}

func (s *fakeStream) Context() context.Context { return s.ctx }

func (s *fakeStream) Recv() (*agentv1.AgentMessage, error) {
	s.recvCalls++
	if len(s.incoming) == 0 {
		return nil, io.EOF
	}
	msg := s.incoming[0]
	s.incoming = s.incoming[1:]
	return msg, nil
}

func (s *fakeStream) Send(msg *agentv1.BackendMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, msg)
	return nil
}

// sentFrames returns a snapshot of the frames sent so far, safe to call while
// a background pusher is still writing.
func (s *fakeStream) sentFrames() []*agentv1.BackendMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*agentv1.BackendMessage(nil), s.sent...)
}

func authenticatedContext(t *testing.T, srv *Server, token string) context.Context {
	t.Helper()
	ctx, err := srv.authenticate(metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+token)))
	if err != nil {
		t.Fatalf("authenticate(%q): %v", token, err)
	}
	return ctx
}

func TestConnectRejectsMissingTokenBeforeReadingFrames(t *testing.T) {
	// Embedded methods are intentionally nil: an unauthenticated stream must
	// be rejected before reading any client-controlled frame or querying storage.
	stream := &fakeStream{ctx: context.Background()}
	err := NewServer(nil, &tokenStore{}, nil, nil, nil, nil).Connect(stream)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated, got %v", err)
	}
	if stream.recvCalls != 0 {
		t.Fatalf("未认证流不应读取首帧，recvCalls=%d", stream.recvCalls)
	}
}

func TestStreamInterceptorRejectsMissingAndInvalidTokens(t *testing.T) {
	cases := []struct {
		name string
		ctx  context.Context
	}{
		{name: "missing metadata", ctx: context.Background()},
		{name: "missing header", ctx: metadata.NewIncomingContext(context.Background(), metadata.MD{})},
		{name: "wrong scheme", ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Basic abc"))},
		{name: "invalid token", ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer wrong"))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := NewServer(nil, &tokenStore{err: inventory.ErrNotFound}, nil, nil, nil, nil)
			stream := &fakeStream{ctx: tc.ctx}
			err := srv.StreamInterceptor(nil, stream, &grpc.StreamServerInfo{}, func(any, grpc.ServerStream) error {
				t.Fatal("handler must not run for invalid credentials")
				return nil
			})
			if status.Code(err) != codes.Unauthenticated {
				t.Fatalf("expected Unauthenticated, got %v", err)
			}
		})
	}
}

func TestStreamInterceptorBindsInstallationToToken(t *testing.T) {
	store := &tokenStore{inst: inventory.AgentInstallation{
		InstallationID: "inst-1",
		OrganizationID: "org-1",
		EndpointID:     "ep-1",
	}}
	srv := NewServer(nil, store, nil, nil, nil, nil)
	stream := &fakeStream{ctx: metadata.NewIncomingContext(context.Background(),
		metadata.Pairs("authorization", "Bearer tok-1"))}

	var got authContext
	err := srv.StreamInterceptor(nil, stream, &grpc.StreamServerInfo{}, func(_ any, ss grpc.ServerStream) error {
		var ok bool
		got, ok = authContextFrom(ss.Context())
		if !ok {
			t.Fatal("handler context missing authenticated installation")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("StreamInterceptor: %v", err)
	}
	if got.Installation.InstallationID != "inst-1" || got.TokenHash == "" {
		t.Fatalf("bound installation = %+v", got)
	}
	if store.lastHash != got.TokenHash {
		t.Fatalf("token lookup hash = %q, want %q", store.lastHash, got.TokenHash)
	}
}

func TestConnectRejectsHelloInstallationMismatch(t *testing.T) {
	store := &tokenStore{inst: inventory.AgentInstallation{InstallationID: "inst-1", EndpointID: "ep-1"}}
	srv := NewServer(nil, store, nil, nil, nil, nil)
	ctx := authenticatedContext(t, srv, "tok-1")
	stream := &fakeStream{ctx: ctx, incoming: []*agentv1.AgentMessage{
		{Body: &agentv1.AgentMessage_Hello{Hello: &agentv1.AgentHello{InstallationId: "inst-other"}}},
	}}
	err := srv.Connect(stream)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated, got %v", err)
	}
}

func TestConnectAcceptsMatchingHello(t *testing.T) {
	store := &tokenStore{inst: inventory.AgentInstallation{
		InstallationID: "inst-1",
		OrganizationID: "org-1",
		EndpointID:     "ep-1",
	}}
	srv := NewServer(nil, store, nil, nil, nil, nil)
	ctx := authenticatedContext(t, srv, "tok-1")
	stream := &fakeStream{ctx: ctx, incoming: []*agentv1.AgentMessage{
		{Body: &agentv1.AgentMessage_Hello{Hello: &agentv1.AgentHello{InstallationId: "inst-1"}}},
	}}
	if err := srv.Connect(stream); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if len(stream.sent) == 0 {
		t.Fatal("expected Welcome frame")
	}
	welcome := stream.sent[0].GetWelcome()
	if welcome == nil || welcome.EndpointId != "ep-1" {
		t.Fatalf("first frame = %+v, want Welcome(ep-1)", stream.sent[0])
	}
}
