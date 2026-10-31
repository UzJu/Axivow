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
	signer    PolicySigner
}

func NewServer(logger *slog.Logger, inv inventory.Store, assets inventory.AssetStore, pol policy.Store, rt runtime.Store, signer PolicySigner) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{logger: logger, inventory: inv, assets: assets, policies: pol, runtime: rt, signer: signer}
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
	if err := stream.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Welcome{
			Welcome: &agentv1.AgentWelcome{EndpointId: inst.EndpointID, ServerTimeUnixNano: time.Now().UnixNano()},
		},
	}); err != nil {
		return err
	}
	if err := s.deliverPolicy(stream.Context(), stream, inst); err != nil {
		return err
	}
	if err := s.deliverPendingActions(stream.Context(), stream, inst); err != nil {
		return err
	}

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
			if err := s.handleEvents(stream, inst, hello, body.Events); err != nil {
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
			if err := s.handleActionResult(stream.Context(), stream, inst, body.ActionResult); err != nil {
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
	if _, err := s.runtime.IngestEvents(stream.Context(), inst.OrganizationID, events); err != nil {
		return err
	}
	ack := &agentv1.AgentAck{AcknowledgedThroughSequence: maxSeq}
	for _, e := range batch.Events {
		ack.AcceptedEventIds = append(ack.AcceptedEventIds, e.EventId)
	}
	return stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{Ack: ack}})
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
func (s *Server) deliverPolicy(ctx context.Context, stream agentv1.AgentControlService_ConnectServer, inst inventory.AgentInstallation) error {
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
	return stream.Send(&agentv1.BackendMessage{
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

// deliverPendingActions sends queued endpoint actions as idempotent commands.
func (s *Server) deliverPendingActions(ctx context.Context, stream agentv1.AgentControlService_ConnectServer, inst inventory.AgentInstallation) error {
	if s.runtime == nil {
		return nil
	}
	actions, err := s.runtime.PendingActionsForEndpoint(ctx, inst.OrganizationID, inst.EndpointID)
	if err != nil {
		return err
	}
	for _, a := range actions {
		action := agentv1.ControlAction_CONTROL_ACTION_UNSPECIFIED
		switch a.Type {
		case "kill_switch":
			action = agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH
		case "uninstall":
			action = agentv1.ControlAction_CONTROL_ACTION_UNINSTALL
		case "recover":
			action = agentv1.ControlAction_CONTROL_ACTION_RECOVER
		default:
			continue // upgrade 由 UpgradeOffer 通道处理，此项跳过
		}
		cmd := &agentv1.ControlCommand{
			CommandId:  a.ID,
			Action:     action,
			TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
			TargetId:   a.TargetID,
			Reason:     a.Reason,
		}
		if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Command{Command: cmd}}); err != nil {
			return err
		}
		if err := s.runtime.MarkActionDelivered(ctx, inst.OrganizationID, a.ID); err != nil {
			return err
		}
	}
	return nil
}

// handleActionResult records the agent-reported outcome. A command is never
// marked succeeded unless the agent reports SUCCEEDED.
func (s *Server) handleActionResult(ctx context.Context, stream agentv1.AgentControlService_ConnectServer, inst inventory.AgentInstallation, result *agentv1.ActionResult) error {
	if result == nil || result.CommandId == "" {
		return nil
	}
	var status runtime.ActionStatus
	switch result.Status {
	case agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED:
		status = runtime.ActionAcknowledged
	case agentv1.ActionStatus_ACTION_STATUS_EXECUTING:
		status = runtime.ActionExecuting
	case agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED:
		status = runtime.ActionSucceeded
	case agentv1.ActionStatus_ACTION_STATUS_FAILED:
		status = runtime.ActionFailed
	case agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED:
		status = runtime.ActionUnsupported
	case agentv1.ActionStatus_ACTION_STATUS_RECOVERED:
		status = runtime.ActionRecovered
	default:
		status = runtime.ActionAcknowledged
	}
	_, err := s.runtime.UpdateActionStatus(ctx, inst.OrganizationID, result.CommandId, status, result.Reason)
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
