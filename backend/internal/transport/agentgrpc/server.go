// Package agentgrpc 承载 Agent gRPC 控制流服务端：AgentControlService.Connect 双向流。
package agentgrpc

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/policy"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	"github.com/UzJu/Axivow/backend/internal/toolgrant"
)

// revocationCheckInterval bounds how long a revoked agent can keep an
// established stream before the next revalidation closes it.
const revocationCheckInterval = 30 * time.Second

// defaultPushInterval is how often an established stream re-checks pending
// endpoint actions (including upgrades) and pushes newly queued commands.
const defaultPushInterval = 5 * time.Second

// upgradeOfferTTL bounds how long an Agent may take to download and apply an
// offered upgrade before the offer is considered expired.
const defaultUpgradeOfferTTL = 24 * time.Hour

// defaultCommandTTL bounds how long a pushed ControlCommand stays executable
// on the Agent. Agents reject expired commands.
const defaultCommandTTL = time.Hour

// policySnapshotTTL is how long a signed policy snapshot stays valid.
const policySnapshotTTL = 30 * 24 * time.Hour

// authContext is the installation bound to the Bearer token by the
// interceptors and made available to the Connect handler.
type authContext struct {
	Installation inventory.AgentInstallation
	TokenHash    string
}

type authContextKey struct{}

func withAuthContext(ctx context.Context, a authContext) context.Context {
	return context.WithValue(ctx, authContextKey{}, a)
}

func authContextFrom(ctx context.Context) (authContext, bool) {
	a, ok := ctx.Value(authContextKey{}).(authContext)
	return a, ok
}

// Server authenticates every RPC with the per-Agent Bearer token and binds it
// to an installation. No client certificate or mTLS is used.
type Server struct {
	agentv1.UnimplementedAgentControlServiceServer
	logger    *slog.Logger
	inventory inventory.Store
	assets    inventory.AssetStore
	policies  policy.Store
	runtime   runtime.Store
	judgments *judgment.Runner
	// approvals validates and consumes approval grants before/after delivery.
	// Nil keeps the legacy delivery path (tests, capability-unaware setups).
	approvals approval.Service
	// egress stores model endpoint egress state reported by the agent. Nil
	// drops reports without failing the stream.
	egress inventory.ModelEgressStore
	// toolGrants answers synchronous AuthorizeRuntimeAction calls. Nil returns
	// require_approval with an explicit unavailable reason (fail-safe).
	toolGrants    toolgrant.Service
	signer        PolicySigner
	releaseLoader func() ([]inventory.AgentRelease, error)
	pushInterval  time.Duration
	// rollouts records Agent-reported upgrade progress on rollout targets. Nil
	// keeps the legacy single-endpoint upgrade path.
	rollouts rolloutTracker
	// commandTTL 是下发 ControlCommand 的有效期；upgradeOfferTTL 是
	// UpgradeOffer 的有效期。两者都可由配置覆盖。
	commandTTL      time.Duration
	upgradeOfferTTL time.Duration
}

// Option customizes the control server.
type Option func(*Server)

// WithAgentReleasesDir points the server at the read-only release directory
// (release-index.yaml plus artifacts) used to resolve UpgradeOffer details.
// Without it, upgrade actions stay pending and no offer is sent.
func WithAgentReleasesDir(dir string) Option {
	return func(s *Server) {
		s.releaseLoader = func() ([]inventory.AgentRelease, error) {
			return inventory.LoadReleaseIndex(dir)
		}
	}
}

// WithAgentReleaseLoader overrides how the release index is loaded. Production
// uses it to merge the deployment directory with console uploads.
func WithAgentReleaseLoader(loader func() ([]inventory.AgentRelease, error)) Option {
	return func(s *Server) {
		if loader != nil {
			s.releaseLoader = loader
		}
	}
}

// WithCommandTTL overrides how long a pushed ControlCommand stays executable.
func WithCommandTTL(ttl time.Duration) Option {
	return func(s *Server) {
		if ttl > 0 {
			s.commandTTL = ttl
		}
	}
}

// WithUpgradeOfferTTL overrides how long an UpgradeOffer stays valid.
func WithUpgradeOfferTTL(ttl time.Duration) Option {
	return func(s *Server) {
		if ttl > 0 {
			s.upgradeOfferTTL = ttl
		}
	}
}

// WithJudgmentRunner enables the unary JudgeRuntimeEvent RPC. A nil runner
// leaves the RPC returning an explicit unavailable error.
func WithJudgmentRunner(runner *judgment.Runner) Option {
	return func(s *Server) {
		s.judgments = runner
	}
}

// WithApprovals injects the shared approval service used to validate and
// consume grants for approval-linked actions before delivery. Production
// assembly must always pass the same service the HTTP approval API uses; a nil
// service keeps the legacy path for tests and capability-unaware setups.
func WithApprovals(approvals approval.Service) Option {
	return func(s *Server) {
		s.approvals = approvals
	}
}

// WithToolGrants injects the tool/data authorization service used by the
// unary AuthorizeRuntimeAction RPC. A nil service makes the RPC return
// require_approval with reason_code=authorization_unavailable.
func WithToolGrants(grants toolgrant.Service) Option {
	return func(s *Server) {
		s.toolGrants = grants
	}
}

// WithEgressStore installs the model endpoint egress state store. Without it,
// EgressReport frames are accepted and dropped.
func WithEgressStore(store inventory.ModelEgressStore) Option {
	return func(s *Server) {
		s.egress = store
	}
}

func NewServer(logger *slog.Logger, inv inventory.Store, assets inventory.AssetStore, pol policy.Store, rt runtime.Store, signer PolicySigner, opts ...Option) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		logger:          logger,
		inventory:       inv,
		assets:          assets,
		policies:        pol,
		runtime:         rt,
		signer:          signer,
		pushInterval:    defaultPushInterval,
		commandTTL:      defaultCommandTTL,
		upgradeOfferTTL: defaultUpgradeOfferTTL,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// UnaryInterceptor authenticates unary RPCs with the Agent Bearer token.
func (s *Server) UnaryInterceptor(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	ctx, err := s.authenticate(ctx)
	if err != nil {
		return nil, err
	}
	return handler(ctx, req)
}

// StreamInterceptor authenticates streams with the Agent Bearer token and
// exposes the bound installation through the stream context.
func (s *Server) StreamInterceptor(srv any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	ctx, err := s.authenticate(stream.Context())
	if err != nil {
		return err
	}
	return handler(srv, &authenticatedStream{ServerStream: stream, ctx: ctx})
}

// authenticate validates `authorization: Bearer <token>` from the incoming
// metadata, hashes the token and resolves the bound installation. Invalid or
// revoked tokens yield Unauthenticated.
func (s *Server) authenticate(ctx context.Context) (context.Context, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "缺少 Agent Bearer 令牌")
	}
	token, ok := bearerToken(md)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "缺少 Agent Bearer 令牌")
	}
	tokenHash := identity.HashToken(token)
	inst, err := s.inventory.GetAgentInstallationByToken(ctx, tokenHash)
	if err != nil {
		return nil, status.Error(codes.Unauthenticated, "Agent 令牌无效或已撤销")
	}
	return withAuthContext(ctx, authContext{Installation: inst, TokenHash: tokenHash}), nil
}

// bearerToken extracts the credential from an `Authorization: Bearer <token>`
// metadata value. The scheme comparison is case-insensitive.
func bearerToken(md metadata.MD) (string, bool) {
	const prefix = "bearer "
	for _, value := range md.Get("authorization") {
		if len(value) <= len(prefix) || !strings.EqualFold(value[:len(prefix)], prefix) {
			continue
		}
		token := strings.TrimSpace(value[len(prefix):])
		if token != "" {
			return token, true
		}
	}
	return "", false
}

// authenticatedStream overrides the context with the one carrying the
// authenticated installation.
type authenticatedStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *authenticatedStream) Context() context.Context { return s.ctx }
