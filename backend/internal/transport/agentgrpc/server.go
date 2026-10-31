// Package agentgrpc 承载 Agent gRPC 控制流服务端：AgentControlService.Connect 双向流。
package agentgrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/policy"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// revocationCheckInterval bounds how long a revoked agent can keep an
// established stream before the next revalidation closes it.
const revocationCheckInterval = 30 * time.Second

// defaultPushInterval is how often an established stream re-checks pending
// endpoint actions (including upgrades) and pushes newly queued commands.
const defaultPushInterval = 5 * time.Second

// upgradeOfferTTL bounds how long an Agent may take to download and apply an
// offered upgrade before the offer is considered expired.
const upgradeOfferTTL = 24 * time.Hour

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
	logger        *slog.Logger
	inventory     inventory.Store
	assets        inventory.AssetStore
	policies      policy.Store
	runtime       runtime.Store
	signer        PolicySigner
	releaseLoader func() ([]inventory.AgentRelease, error)
	pushInterval  time.Duration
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

func NewServer(logger *slog.Logger, inv inventory.Store, assets inventory.AssetStore, pol policy.Store, rt runtime.Store, signer PolicySigner, opts ...Option) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		logger:       logger,
		inventory:    inv,
		assets:       assets,
		policies:     pol,
		runtime:      rt,
		signer:       signer,
		pushInterval: defaultPushInterval,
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
	if err := s.deliverPolicy(stream.Context(), out, inst); err != nil {
		return err
	}
	if err := s.deliverPending(stream.Context(), out, inst, hello.Os, hello.Architecture); err != nil {
		return err
	}

	// New actions (including upgrades) can be queued while the stream is
	// established. A lightweight goroutine polls and pushes them; the stream
	// context and this defer stop it when the stream ends.
	pushCtx, stopPush := context.WithCancel(stream.Context())
	var pushWG sync.WaitGroup
	pushWG.Add(1)
	go func() {
		defer pushWG.Done()
		s.pushPending(pushCtx, out, inst, hello.Os, hello.Architecture)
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
		}
	}
}

func (s *Server) handleHeartbeat(ctx context.Context, inst inventory.AgentInstallation, hello *agentv1.AgentHello, hb *agentv1.AgentHeartbeat) error {
	return s.inventory.TouchEndpoint(ctx, inst.OrganizationID, inst.EndpointID, inventory.EndpointOnline, hello.AgentVersion)
}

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

// handleAssetSnapshot upserts each observed asset and, for a complete scan,
// tombstones source keys that are no longer present. A partial scan never
// implies removal.
func (s *Server) handleAssetSnapshot(ctx context.Context, inst inventory.AgentInstallation, snap *agentv1.AssetSnapshot) error {
	if snap == nil || s.assets == nil {
		return nil
	}
	observedAt := time.Unix(0, snap.ObservedAtUnixNano)
	if snap.ObservedAtUnixNano == 0 {
		observedAt = time.Now().UTC()
	}
	// 按 source_scope 分组收集本次出现的 key；tombstone 必须按 scope 进行，
	// 且只在本快照 complete 时执行。
	presentByScope := map[string][]string{}
	for _, item := range snap.Items {
		if item.SourceKey == "" {
			continue
		}
		asset := inventory.Asset{
			ID:        item.AssetId,
			AssetType: mapAssetType(item.AssetType),
			Name:      item.SourceKey,
			Observed:  true,
			CreatedAt: observedAt,
			UpdatedAt: observedAt,
		}
		version := inventory.AssetVersion{
			AssetID:      item.AssetId,
			Version:      item.Version,
			ContentHash:  item.ContentHash,
			ContentState: mapContentState(item.ContentState),
			ByteSize:     0,
		}
		obs := inventory.EndpointAssetObservation{
			EndpointID:      inst.EndpointID,
			AssetID:         item.AssetId,
			SourceScope:     sourceScope(item, snap.SourceScope),
			SourceKey:       item.SourceKey,
			SourcePath:      item.SourcePath,
			PermissionState: mapPermissionState(item.PermissionState),
			State:           "observed",
		}
		scope := obs.SourceScope
		if err := s.assets.UpsertAssetObservation(ctx, inst.OrganizationID, asset, version, obs); err != nil {
			return err
		}
		presentByScope[scope] = append(presentByScope[scope], item.SourceKey)
	}
	if snap.Complete {
		for scope, keys := range presentByScope {
			if err := s.assets.TombstoneAbsentObservations(ctx, inst.OrganizationID, inst.EndpointID, scope, keys); err != nil {
				return err
			}
		}
	}
	return nil
}

func sourceScope(item *agentv1.AssetItem, snapshotScope string) string {
	if item.SourceScope != "" {
		return item.SourceScope
	}
	if snapshotScope != "" {
		return snapshotScope
	}
	return "unknown"
}

func mapAssetType(t agentv1.AssetType) inventory.AssetType {
	switch t {
	case agentv1.AssetType_ASSET_TYPE_SKILL:
		return inventory.AssetTypeSkill
	case agentv1.AssetType_ASSET_TYPE_MCP_SERVER:
		return inventory.AssetTypeMCPServer
	case agentv1.AssetType_ASSET_TYPE_PLUGIN:
		return inventory.AssetTypePlugin
	case agentv1.AssetType_ASSET_TYPE_PROMPT:
		return inventory.AssetTypePrompt
	case agentv1.AssetType_ASSET_TYPE_MODEL_ENDPOINT:
		return inventory.AssetTypeModelEndpoint
	case agentv1.AssetType_ASSET_TYPE_HOOK:
		return inventory.AssetTypeHook
	case agentv1.AssetType_ASSET_TYPE_WORKSPACE:
		return inventory.AssetTypeWorkspace
	default:
		return inventory.AssetTypeAgent
	}
}

func mapContentState(s agentv1.AssetContentState) string {
	switch s {
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_PENDING_UPLOAD:
		return "pending_upload"
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_UPLOADED:
		return "uploaded"
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_SCANNING:
		return "scanning"
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_SCANNED:
		return "scanned"
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_FAILED:
		return "failed"
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_TOO_LARGE:
		return "too_large"
	default:
		return ""
	}
}

func mapPermissionState(s agentv1.PermissionState) string {
	switch s {
	case agentv1.PermissionState_PERMISSION_STATE_PERMISSION_DENIED:
		return "permission_denied"
	case agentv1.PermissionState_PERMISSION_STATE_NOT_FOUND:
		return "not_found"
	case agentv1.PermissionState_PERMISSION_STATE_UNSUPPORTED:
		return "unsupported"
	default:
		return "observed"
	}
}

// deliverPolicy sends the latest published policy (if any) as a signed-shape
// snapshot. First stage does not yet sign snapshots; agents treat the
// platform TLS channel as the trust boundary and parse only known fields.
func (s *Server) deliverPolicy(ctx context.Context, out *sendQueue, inst inventory.AgentInstallation) error {
	if s.policies == nil {
		return nil
	}
	yamlText, version, ok, err := s.policies.PublishedPolicy(ctx, inst.OrganizationID)
	if err != nil || !ok {
		return err
	}
	expires := time.Now().Add(30 * 24 * time.Hour).UnixNano()
	payload := policySignPayload(version, expires, []byte(yamlText))
	var signature []byte
	if s.signer != nil {
		signature = s.signer.Sign(payload)
	}
	return out.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Policy{Policy: &agentv1.PolicySnapshot{
			PolicyVersion:     version,
			Revision:          version,
			PolicyYaml:        []byte(yamlText),
			Signature:         signature,
			ExpiresAtUnixNano: expires,
		}},
	})
}

// policySignPayload is the canonical byte sequence an agent verifies. It binds
// the version, expiry and YAML together so none can be swapped independently.
func policySignPayload(version string, expiresAtUnixNano int64, yaml []byte) []byte {
	return []byte(fmt.Sprintf("axivow-policy\n%s\n%d\n", version, expiresAtUnixNano) + string(yaml))
}

// pushPending polls pending endpoint actions at a fixed interval and pushes
// them over the established stream. It stops when ctx is cancelled (stream
// closed) or after a stream send fails.
func (s *Server) pushPending(ctx context.Context, out *sendQueue, inst inventory.AgentInstallation, osName, arch string) {
	interval := s.pushInterval
	if interval <= 0 {
		interval = defaultPushInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.deliverPending(ctx, out, inst, osName, arch); err != nil {
				if out.Err() != nil {
					return
				}
				s.logger.Warn("推送待执行端点动作失败", "endpoint_id", inst.EndpointID, "error", err)
			}
		}
	}
}

// deliverPending sends queued endpoint actions as idempotent commands and
// pending upgrade actions as UpgradeOffer frames. An upgrade action without a
// matching release artifact for the Agent's OS/arch is left pending so it
// remains visible for querying and retry.
func (s *Server) deliverPending(ctx context.Context, out *sendQueue, inst inventory.AgentInstallation, osName, arch string) error {
	if s.runtime == nil {
		return nil
	}
	actions, err := s.runtime.PendingActionsForEndpoint(ctx, inst.OrganizationID, inst.EndpointID)
	if err != nil {
		return err
	}
	var releases []inventory.AgentRelease
	releasesLoaded := false
	for _, a := range actions {
		if a.Type == "upgrade" {
			if s.releaseLoader == nil {
				continue
			}
			if !releasesLoaded {
				releases, err = s.releaseLoader()
				if err != nil {
					return err
				}
				releasesLoaded = true
			}
			release, ok := inventory.FindRelease(releases, a.Reason, osName, arch)
			if !ok {
				continue
			}
			offer := &agentv1.UpgradeOffer{
				JobId:            a.ID,
				Version:          release.Version,
				Os:               release.OS,
				Architecture:     release.Arch,
				ArtifactSha256:   release.FileSHA256,
				DeadlineUnixNano: time.Now().Add(upgradeOfferTTL).UnixNano(),
			}
			if err := out.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_UpgradeOffer{UpgradeOffer: offer}}); err != nil {
				return err
			}
			if err := s.runtime.MarkActionDelivered(ctx, inst.OrganizationID, a.ID); err != nil {
				return err
			}
			continue
		}
		action := agentv1.ControlAction_CONTROL_ACTION_UNSPECIFIED
		switch a.Type {
		case "kill_switch":
			action = agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH
		case "uninstall":
			action = agentv1.ControlAction_CONTROL_ACTION_UNINSTALL
		case "recover":
			action = agentv1.ControlAction_CONTROL_ACTION_RECOVER
		default:
			continue
		}
		cmd := &agentv1.ControlCommand{
			CommandId:  a.ID,
			Action:     action,
			TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
			TargetId:   a.TargetID,
			Reason:     a.Reason,
		}
		if err := out.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Command{Command: cmd}}); err != nil {
			return err
		}
		if err := s.runtime.MarkActionDelivered(ctx, inst.OrganizationID, a.ID); err != nil {
			return err
		}
	}
	return nil
}

// mapActionResultStatus maps the Agent-reported ActionResult status. An
// unspecified status is not evidence of an outcome and is ignored.
func mapActionResultStatus(s agentv1.ActionStatus) (runtime.ActionStatus, bool) {
	switch s {
	case agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED:
		return runtime.ActionAcknowledged, true
	case agentv1.ActionStatus_ACTION_STATUS_EXECUTING:
		return runtime.ActionExecuting, true
	case agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED:
		return runtime.ActionSucceeded, true
	case agentv1.ActionStatus_ACTION_STATUS_FAILED:
		return runtime.ActionFailed, true
	case agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED:
		return runtime.ActionUnsupported, true
	case agentv1.ActionStatus_ACTION_STATUS_RECOVERED:
		return runtime.ActionRecovered, true
	default:
		return "", false
	}
}

// mapUpgradeOutcome maps an Agent-reported upgrade outcome to the terminal
// control-action status. Intermediate stages carry no outcome and are ignored.
func mapUpgradeOutcome(outcome agentv1.UpgradeOutcome) (runtime.ActionStatus, bool) {
	switch outcome {
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED:
		return runtime.ActionSucceeded, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED:
		return runtime.ActionFailed, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK:
		return runtime.ActionRolledBack, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_EXPIRED:
		return runtime.ActionExpired, true
	default:
		return "", false
	}
}

// handleActionResult records the agent-reported outcome. A command is never
// marked succeeded unless the agent reports SUCCEEDED, and an uninstall only
// moves the endpoint to uninstalled after that explicit confirmation.
func (s *Server) handleActionResult(ctx context.Context, inst inventory.AgentInstallation, result *agentv1.ActionResult) error {
	if result == nil || result.CommandId == "" || s.runtime == nil {
		return nil
	}
	status, ok := mapActionResultStatus(result.Status)
	if !ok {
		return nil
	}
	action, err := s.runtime.GetAction(ctx, inst.OrganizationID, result.CommandId)
	if errors.Is(err, runtime.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	// An Agent may only report on actions assigned to its own endpoint.
	if action.TargetType != "endpoint" || action.TargetID != inst.EndpointID {
		return nil
	}
	// Upgrades report through UpgradeResult; an ActionResult is not a valid
	// success channel for them.
	if action.Type == "upgrade" {
		return nil
	}
	if _, err := s.runtime.UpdateActionStatus(ctx, inst.OrganizationID, action.ID, status, result.Reason); err != nil {
		return err
	}
	if action.Type != "uninstall" || s.inventory == nil {
		return nil
	}
	switch result.Status {
	case agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED:
		// SetEndpointStatus also clears the installation token for uninstalled
		// endpoints, so a removed Agent cannot authenticate again.
		return s.inventory.SetEndpointStatus(ctx, inst.OrganizationID, inst.EndpointID, inventory.EndpointUninstalled)
	case agentv1.ActionStatus_ACTION_STATUS_FAILED:
		// Partial cleanup is recoverable and must never be shown as uninstalled.
		target := inventory.EndpointUninstallFailed
		if uninstallPartiallyFailed(result.Reason) {
			target = inventory.EndpointUninstallPartial
		}
		return s.inventory.SetEndpointStatus(ctx, inst.OrganizationID, inst.EndpointID, target)
	default:
		// acknowledged/executing/unsupported keep the current endpoint state.
		return nil
	}
}

// uninstallPartiallyFailed reports whether a failed uninstall removed only
// part of the Axivow-owned components and can be retried from the endpoint.
func uninstallPartiallyFailed(reason string) bool {
	return strings.Contains(strings.ToLower(reason), "partial")
}

// handleUpgradeResult records the Agent-reported upgrade outcome. Only an
// explicit SUCCEEDED result marks the upgrade action succeeded; rolled back
// and expired outcomes are terminal but distinct from success.
func (s *Server) handleUpgradeResult(ctx context.Context, inst inventory.AgentInstallation, result *agentv1.UpgradeResult) error {
	if result == nil || result.JobId == "" || s.runtime == nil {
		return nil
	}
	status, ok := mapUpgradeOutcome(result.Outcome)
	if !ok {
		return nil
	}
	action, err := s.runtime.GetAction(ctx, inst.OrganizationID, result.JobId)
	if errors.Is(err, runtime.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if action.Type != "upgrade" || action.TargetType != "endpoint" || action.TargetID != inst.EndpointID {
		return nil
	}
	_, err = s.runtime.UpdateActionStatus(ctx, inst.OrganizationID, action.ID, status, result.Reason)
	return err
}

// handleCapabilities persists the endpoint's reported capability matrix.
func (s *Server) handleCapabilities(ctx context.Context, inst inventory.AgentInstallation, report *agentv1.CapabilityReport) error {
	if report == nil {
		return nil
	}
	caps := make([]inventory.Capability, 0, len(report.Capabilities))
	for _, c := range report.Capabilities {
		state := "unknown"
		switch c.State {
		case agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED:
			state = "supported"
		case agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED:
			state = "unsupported"
		case agentv1.CapabilityState_CAPABILITY_STATE_MANAGED_OVERRIDE:
			state = "managed_override"
		case agentv1.CapabilityState_CAPABILITY_STATE_PERMISSION_DENIED:
			state = "permission_denied"
		case agentv1.CapabilityState_CAPABILITY_STATE_PLANNED:
			state = "planned"
		case agentv1.CapabilityState_CAPABILITY_STATE_FAILED:
			state = "failed"
		}
		caps = append(caps, inventory.Capability{
			AgentProduct:   c.AgentProduct,
			ProductVersion: c.ProductVersion,
			AdapterVersion: c.AdapterVersion,
			Surface:        c.Surface,
			Capability:     c.Capability,
			State:          state,
			Actions:        c.Actions,
			Reason:         c.Reason,
		})
	}
	return s.inventory.SetEndpointCapabilities(ctx, inst.OrganizationID, inst.EndpointID, caps)
}
