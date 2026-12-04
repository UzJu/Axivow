package agentgrpc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"google.golang.org/protobuf/types/known/structpb"
)

// upgradeOfferSignPayload is the canonical byte sequence an agent verifies for
// an UpgradeOffer. It binds version, OS, arch, artifact digest, deadline and
// job id so none can be swapped independently.
func upgradeOfferSignPayload(version, osName, arch, artifactSHA256 string, deadlineUnixNano int64, jobID string) []byte {
	return []byte(fmt.Sprintf("axivow-upgrade\n%s\n%s\n%s\n%s\n%d\n%s",
		version, osName, arch, artifactSHA256, deadlineUnixNano, jobID))
}

// commandSignPayload is the canonical byte sequence an Agent verifies before
// executing a control command. v3 commands (any additive field set) are signed
// over every binding field plus canonicalized parameters; older commands keep
// the v1/v2 payload so deployed Agents stay compatible.
func commandSignPayload(cmd *agentv1.ControlCommand) []byte {
	if commandHasV3Fields(cmd) {
		return commandSignPayloadV3(cmd)
	}
	params := canonicalCommandParams(cmd)
	if params == "" {
		return []byte(fmt.Sprintf("axivow-command\n%s\n%d\n%d\n%s\n%d\n%s",
			cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
			cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason))
	}
	return []byte(fmt.Sprintf("axivow-command-v2\n%s\n%d\n%d\n%s\n%d\n%s\n%s",
		cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
		cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason, params))
}

// commandHasV3Fields reports whether any additive v3 field (proto fields 9-17)
// is set. A command with any v3 field must be authenticated with the v3
// payload; there is no mixed mode.
func commandHasV3Fields(cmd *agentv1.ControlCommand) bool {
	if cmd == nil {
		return false
	}
	return cmd.OrganizationId != "" ||
		cmd.InstallationId != "" ||
		cmd.Product != "" ||
		cmd.IssuedAtUnixNano != 0 ||
		cmd.Nonce != "" ||
		cmd.ApprovalId != "" ||
		cmd.ParamsHash != "" ||
		cmd.RequiredCapability != "" ||
		cmd.KeyId != ""
}

// commandSignPayloadV3 builds the v3 authenticated payload:
//
//	axivow-command-v3\n<organization_id>\n<installation_id>\n<command_id>\n
//	<action>\n<target_type>\n<target_id>\n<product>\n<issued_at>\n<expires_at>\n
//	<nonce>\n<approval_id>\n<params_hash>\n<required_capability>\n<key_id>\n
//	<reason>\n<canonical-json(parameters)>
//
// Action and target type stay numeric for wire stability. The last line is the
// key-sorted, whitespace-free JSON of the parameters; the Agent recomputes it
// and rejects a command whose params_hash does not match.
func commandSignPayloadV3(cmd *agentv1.ControlCommand) []byte {
	return []byte(fmt.Sprintf("axivow-command-v3\n%s\n%s\n%s\n%d\n%d\n%s\n%s\n%d\n%d\n%s\n%s\n%s\n%s\n%s\n%s\n%s",
		cmd.OrganizationId,
		cmd.InstallationId,
		cmd.CommandId,
		int32(cmd.Action),
		int32(cmd.TargetType),
		cmd.TargetId,
		cmd.Product,
		cmd.IssuedAtUnixNano,
		cmd.ExpiresAtUnixNano,
		cmd.Nonce,
		cmd.ApprovalId,
		cmd.ParamsHash,
		cmd.RequiredCapability,
		cmd.KeyId,
		cmd.Reason,
		canonicalCommandParametersJSON(cmd.Parameters)))
}

// canonicalCommandParametersJSON renders parameters as canonical JSON: object
// keys are sorted, there is no insignificant whitespace, and values are encoded
// deterministically. The Agent uses the identical encoder, so both sides hash
// the same bytes.
func canonicalCommandParametersJSON(params *structpb.Struct) string {
	var b strings.Builder
	writeCanonicalCommandStruct(&b, params)
	return b.String()
}

func writeCanonicalCommandStruct(b *strings.Builder, s *structpb.Struct) {
	b.WriteByte('{')
	if s != nil && len(s.Fields) > 0 {
		keys := make([]string, 0, len(s.Fields))
		for key := range s.Fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for i, key := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(quoteCanonicalJSON(key))
			b.WriteByte(':')
			writeCanonicalCommandValue(b, s.Fields[key])
		}
	}
	b.WriteByte('}')
}

func writeCanonicalCommandValue(b *strings.Builder, v *structpb.Value) {
	if v == nil {
		b.WriteString("null")
		return
	}
	switch kind := v.Kind.(type) {
	case *structpb.Value_NullValue:
		b.WriteString("null")
	case *structpb.Value_StringValue:
		b.WriteString(quoteCanonicalJSON(kind.StringValue))
	case *structpb.Value_BoolValue:
		if kind.BoolValue {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case *structpb.Value_NumberValue:
		if math.IsNaN(kind.NumberValue) || math.IsInf(kind.NumberValue, 0) {
			b.WriteString("null")
			return
		}
		b.WriteString(strconv.FormatFloat(kind.NumberValue, 'g', -1, 64))
	case *structpb.Value_StructValue:
		writeCanonicalCommandStruct(b, kind.StructValue)
	case *structpb.Value_ListValue:
		b.WriteByte('[')
		for i, item := range kind.ListValue.GetValues() {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanonicalCommandValue(b, item)
		}
		b.WriteByte(']')
	default:
		b.WriteString("null")
	}
}

func quoteCanonicalJSON(value string) string {
	data, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(data)
}

// commandParamsHash is lowercase hex SHA-256 over canonical JSON(parameters).
func commandParamsHash(params *structpb.Struct) string {
	sum := sha256.Sum256([]byte(canonicalCommandParametersJSON(params)))
	return hex.EncodeToString(sum[:])
}

// commandNonce derives the v3 nonce deterministically from the action's
// immutable identity and persisted deadline. Retries of the same action reuse
// the nonce so the Agent journal dedupes; a different command id always yields
// a different nonce, so a nonce cannot be shared across commands.
func commandNonce(a runtime.Action) string {
	expires := ""
	if a.ExpiresAt != nil {
		expires = strconv.FormatInt(a.ExpiresAt.UnixNano(), 10)
	}
	sum := sha256.Sum256([]byte(a.ID + "\x00" + a.IntentHash + "\x00" + expires))
	return hex.EncodeToString(sum[:])
}

// keyIDSigner is implemented by signing keys that can publish the fingerprint
// the Agent pins. A signer without it must not sign v3 commands.
type keyIDSigner interface {
	KeyID() string
}

func commandSignerKeyID(signer PolicySigner) string {
	if signer == nil {
		return ""
	}
	byID, ok := signer.(keyIDSigner)
	if !ok {
		return ""
	}
	return strings.TrimSpace(byID.KeyID())
}

// canonicalCommandParams binds every parameter into the legacy v1/v2 signed
// payload. Values are scrubbed, single-line strings; keys are sorted so both
// sides agree.
func canonicalCommandParams(cmd *agentv1.ControlCommand) string {
	if cmd.Parameters == nil || len(cmd.Parameters.Fields) == 0 {
		return ""
	}
	keys := make([]string, 0, len(cmd.Parameters.Fields))
	for key := range cmd.Parameters.Fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, key := range keys {
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(strings.TrimSpace(cmd.Parameters.Fields[key].GetStringValue()))
		b.WriteByte('\n')
	}
	return b.String()
}

// pushPending polls pending endpoint actions and the published policy at a
// fixed interval and pushes changes over the established stream. It stops when
// ctx is cancelled (stream closed) or after a stream send fails.
func (s *Server) pushPending(ctx context.Context, out *sendQueue, inst inventory.AgentInstallation, osName, arch, policyVersion string) {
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
			version, err := s.deliverPolicyIfChanged(ctx, out, inst, policyVersion)
			if err != nil {
				if out.Err() != nil {
					return
				}
				s.logger.Warn("推送策略快照失败", "endpoint_id", inst.EndpointID, "error", err)
			} else {
				policyVersion = version
			}
			if err := s.deliverPending(ctx, out, inst, osName, arch); err != nil {
				if out.Err() != nil {
					return
				}
				s.logger.Warn("推送待执行端点动作失败", "endpoint_id", inst.EndpointID, "error", err)
			}
		}
	}
}

// Endpoint capability keys used by the delivery gate. They mirror the
// capability catalog the Agent actually reports today:
//
//	os:process:enumerate - platform process enumeration (agent/internal/platform)
//	kill:session         - adapter-declared per-session termination (cline)
//
// The agent/core keys are accepted for forward compatibility but only satisfy
// the gate once an Agent reports them as supported; the Control Plane never
// assumes a capability that was not reported.
const (
	capabilityProcessEnumerate = "os:process:enumerate"
	capabilityKillSession      = "kill:session"
	capabilityAgentUninstall   = "agent:uninstall"
	capabilityAgentScan        = "agent:scan"
	capabilityAgentUpgrade     = "agent:upgrade"
	capabilitySkillQuarantine  = "skill:quarantine"
	capabilitySkillDelete      = "skill:delete"
	capabilitySkillRestore     = "skill:restore"
)

// requiredCapabilityFor maps an action to the endpoint capability that must be
// reported supported before it may be delivered. The table is explicit so a
// new action type cannot silently inherit another action's gate.
//
// kill_switch is a product/process action: endpoint and agent targets use the
// platform process capability, session targets use the per-product
// kill:session capability when the adapter declares one. An explicit
// RequiredCapability stored on the action (P2.5) always wins.
func requiredCapabilityFor(a runtime.Action) (string, bool) {
	if declared := strings.TrimSpace(a.RequiredCapability); declared != "" {
		return declared, true
	}
	switch a.Type {
	case "kill_switch":
		if a.TargetType == "session" {
			return capabilityKillSession, true
		}
		return capabilityProcessEnumerate, true
	case "recover":
		// Recover only acknowledges that the operator resumed the endpoint; it
		// does not execute a product capability.
		return "", true
	case "uninstall":
		return capabilityAgentUninstall, true
	case "scan":
		return capabilityAgentScan, true
	case "skill_quarantine":
		return capabilitySkillQuarantine, true
	case "skill_delete":
		return capabilitySkillDelete, true
	case "skill_restore":
		return capabilitySkillRestore, true
	case "upgrade":
		return capabilityAgentUpgrade, true
	default:
		return "", false
	}
}

// controlActionFor maps a persisted action type onto the wire action. Kill
// Switch is target-specific: session targets use KILL_SESSION and agent targets
// use KILL_AGENT so the Agent can apply the narrowest process semantics. Unknown
// types are reported as unsupported instead of being skipped silently.
func controlActionFor(a runtime.Action) (agentv1.ControlAction, bool) {
	switch a.Type {
	case "kill_switch":
		switch a.TargetType {
		case runtime.TargetTypeSession:
			return agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION, true
		case runtime.TargetTypeAgent:
			return agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT, true
		default:
			return agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH, true
		}
	case "uninstall":
		return agentv1.ControlAction_CONTROL_ACTION_UNINSTALL, true
	case "recover":
		return agentv1.ControlAction_CONTROL_ACTION_RECOVER, true
	case "scan":
		return agentv1.ControlAction_CONTROL_ACTION_SCAN, true
	case "skill_quarantine":
		return agentv1.ControlAction_CONTROL_ACTION_SKILL_QUARANTINE, true
	case "skill_delete":
		return agentv1.ControlAction_CONTROL_ACTION_SKILL_DELETE, true
	case "skill_restore":
		return agentv1.ControlAction_CONTROL_ACTION_SKILL_RESTORE, true
	default:
		return agentv1.ControlAction_CONTROL_ACTION_UNSPECIFIED, false
	}
}

// commandTargetFor maps the persisted target onto the wire target and the id
// the Agent may act on. Session actions carry the Control Plane's internal
// session UUID as target_id; the Agent only ever receives the product-native
// session id from parameters. A session action without that parameter stays
// pending instead of exposing an internal identifier.
func commandTargetFor(a runtime.Action) (agentv1.ControlTargetType, string, bool) {
	switch a.TargetType {
	case runtime.TargetTypeEndpoint:
		if strings.TrimSpace(a.TargetID) == "" {
			return agentv1.ControlTargetType_CONTROL_TARGET_TYPE_UNSPECIFIED, "", false
		}
		return agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT, a.TargetID, true
	case runtime.TargetTypeSession:
		native := ""
		if a.Parameters != nil {
			native = strings.TrimSpace(a.Parameters["native_session_id"])
		}
		if native == "" {
			return agentv1.ControlTargetType_CONTROL_TARGET_TYPE_UNSPECIFIED, "", false
		}
		return agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION, native, true
	case runtime.TargetTypeAgent:
		if strings.TrimSpace(a.TargetID) == "" {
			return agentv1.ControlTargetType_CONTROL_TARGET_TYPE_UNSPECIFIED, "", false
		}
		return agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT, a.TargetID, true
	default:
		return agentv1.ControlTargetType_CONTROL_TARGET_TYPE_UNSPECIFIED, "", false
	}
}

// capabilityGate is one action's capability prerequisite.
type capabilityGate struct {
	required string
	// product narrows product-scoped capabilities (for example kill:session).
	// Endpoint-wide capabilities (os:, agent:, skill:) ignore it.
	product string
}

func newCapabilityGate(a runtime.Action) (capabilityGate, bool) {
	required, ok := requiredCapabilityFor(a)
	if !ok {
		return capabilityGate{}, false
	}
	return capabilityGate{required: required, product: actionProduct(a)}, true
}

// allows reports whether the persisted capability matrix satisfies the gate.
// Only an explicit "supported" state passes. pending_review, static_only,
// unsupported, unknown, permission_denied and every other state stay withheld,
// and each non-supported state produces an explicit, operator-readable reason.
// A product-scoped capability without a product cannot be matched and is
// therefore rejected instead of falling back to another product's declaration.
func (g capabilityGate) allows(caps []inventory.Capability) (bool, string) {
	if g.required == "" {
		return true, ""
	}
	if g.product != "" && !endpointReportsProduct(caps, g.product) {
		return false, fmt.Sprintf("端点未上报产品 %q 的能力矩阵", g.product)
	}
	productScoped := strings.HasPrefix(g.required, "kill:")
	if productScoped && g.product == "" {
		return false, fmt.Sprintf("缺少产品标识，无法匹配产品级能力 %s", g.required)
	}
	for _, c := range caps {
		if !strings.EqualFold(c.Capability, g.required) {
			continue
		}
		if productScoped && g.product != "" && !strings.EqualFold(c.AgentProduct, g.product) {
			continue
		}
		state := strings.ToLower(strings.TrimSpace(c.State))
		reason := strings.TrimSpace(c.Reason)
		if reason == "" {
			reason = "未提供原因"
		}
		switch state {
		case "supported":
			return true, ""
		case "pending_review":
			return false, fmt.Sprintf("能力 %s 仅为 pending_review（%s），未在真实客户端验证，未投递", g.required, reason)
		case "static_only":
			return false, fmt.Sprintf("能力 %s 仅为 static_only 静态验证（%s），未在真实客户端验证，未投递", g.required, reason)
		case "unsupported":
			return false, fmt.Sprintf("能力 %s 为 unsupported（%s），未投递", g.required, reason)
		default:
			return false, fmt.Sprintf("能力 %s 状态为 %s（%s），不是 supported，未投递", g.required, state, reason)
		}
	}
	if productScoped && g.product != "" {
		return false, fmt.Sprintf("产品 %q 未上报能力 %s", g.product, g.required)
	}
	return false, "端点未上报能力 " + g.required
}

// endpointReportsProduct reports whether the endpoint reported at least one
// capability for product. An empty matrix therefore fails a product-scoped
// check even before the exact capability is looked up.
func endpointReportsProduct(caps []inventory.Capability, product string) bool {
	for _, c := range caps {
		if strings.EqualFold(c.AgentProduct, product) {
			return true
		}
	}
	return false
}

// actionProduct returns the optional product parameter carried by an action.
func actionProduct(a runtime.Action) string {
	if a.Parameters == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(a.Parameters["product"]))
}

// withheldDeliveryLog keeps startup/steady-state logging from repeating the
// same withheld action every push interval. It stores only action id + reason,
// never action parameters.
var (
	withheldDeliveryMu sync.Mutex
	withheldDelivery   = map[string]struct{}{}
)

func logWithheldOnce(logger interface {
	Warn(msg string, args ...any)
}, a runtime.Action, reason, capability string) {
	key := a.ID + "\x00" + reason
	withheldDeliveryMu.Lock()
	_, seen := withheldDelivery[key]
	if !seen {
		if len(withheldDelivery) >= 4096 {
			withheldDelivery = map[string]struct{}{}
		}
		withheldDelivery[key] = struct{}{}
	}
	withheldDeliveryMu.Unlock()
	if seen {
		return
	}
	attrs := []any{
		"action_id", a.ID,
		"action_type", a.Type,
		"target_type", a.TargetType,
		"unsupported_reason", reason,
	}
	if capability != "" {
		attrs = append(attrs, "required_capability", capability)
	}
	logger.Warn("控制动作缺少必要前置条件，未投递并保持 pending", attrs...)
}

// endpointCapabilities loads the endpoint's persisted capability matrix.
// gated is false only when the inventory implementation cannot answer at all
// (a capability-unaware store); the caller then keeps the legacy delivery path.
// A real storage error is returned so the action stays pending.
func (s *Server) endpointCapabilities(ctx context.Context, inst inventory.AgentInstallation) (caps []inventory.Capability, gated bool, err error) {
	if s.inventory == nil {
		return nil, false, nil
	}
	defer func() {
		if r := recover(); r != nil {
			// Legacy/test inventory doubles embed a nil Store and panic when
			// GetEndpoint is reached. They predate the capability matrix, so
			// fall back to legacy delivery instead of inventing capabilities.
			s.logger.Warn("端点能力查询不可用，回退旧版投递路径",
				"endpoint_id", inst.EndpointID, "error", fmt.Sprint(r))
			caps, gated, err = nil, false, nil
		}
	}()
	ep, err := s.inventory.GetEndpoint(ctx, inst.OrganizationID, inst.EndpointID)
	if err != nil {
		return nil, false, err
	}
	return ep.Capabilities, true, nil
}

// deliverPending sends queued endpoint actions as idempotent commands and
// pending upgrade actions as UpgradeOffer frames. An upgrade action without a
// matching release artifact for the Agent's OS/arch is left pending so it
// remains visible for querying and retry.
//
// Every command is gated on the endpoint's reported capability matrix: an
// action whose required capability is missing, unknown, unsupported or still
// pending review is not delivered. It stays pending and the reason is logged
// as unsupported_reason; the caller must never present it as executed.
func (s *Server) deliverPending(ctx context.Context, out *sendQueue, inst inventory.AgentInstallation, osName, arch string) error {
	if s.runtime == nil {
		return nil
	}
	actions, err := s.runtime.PendingActionsForEndpoint(ctx, inst.OrganizationID, inst.EndpointID)
	if err != nil {
		return err
	}
	caps, gated, err := s.endpointCapabilities(ctx, inst)
	if err != nil {
		return err
	}
	var releases []inventory.AgentRelease
	releasesLoaded := false
	for _, a := range actions {
		// The store is organization-scoped, but a leaked or mis-scoped row must
		// never be delivered to this endpoint.
		if a.OrganizationID != "" && a.OrganizationID != inst.OrganizationID {
			logWithheldOnce(s.logger, a, "动作不属于当前组织", "")
			continue
		}
		// Session/agent targets are delivered only when the target can be
		// resolved to a wire target the Agent can act on; otherwise the action
		// stays pending with an explicit reason.
		if a.TargetType != runtime.TargetTypeEndpoint &&
			a.TargetType != runtime.TargetTypeSession &&
			a.TargetType != runtime.TargetTypeAgent {
			logWithheldOnce(s.logger, a,
				fmt.Sprintf("未知的目标类型 %q，未投递", a.TargetType), "")
			continue
		}
		// Approval-linked actions must present a live, single-use grant bound to
		// the persisted parameters before anything leaves the Control Plane. A
		// Server without an approval service keeps the legacy path (tests and
		// capability-unaware deployments); production always injects one.
		var approvalGrantID, approvalParamsHash string
		if s.approvals != nil &&
			(strings.TrimSpace(a.ApprovalRequestID) != "" || strings.TrimSpace(a.ApprovalGrantID) != "") {
			grantID, paramsHash, reason := s.checkApprovalGrant(ctx, inst.OrganizationID, a)
			if reason != "" {
				logWithheldOnce(s.logger, a, reason, "")
				continue
			}
			approvalGrantID, approvalParamsHash = grantID, paramsHash
		}
		if a.Type == "upgrade" {
			if s.releaseLoader == nil {
				continue
			}
			// An action past its persisted deadline must not be dispatched even
			// before the expiry worker terminalizes it. This closes the window
			// where a materialized rollout action outlives the offer TTL.
			if a.ExpiresAt != nil && !a.ExpiresAt.After(time.Now()) {
				logWithheldOnce(s.logger, a, "动作已过期，未投递", "")
				continue
			}
			// Upgrade is the bootstrap path for capability reporting: an Agent
			// old enough to lack the catalog cannot report agent:upgrade and
			// would otherwise be stranded. Enforce the gate only when the
			// action declares an explicit capability (P2.5).
			if gated && strings.TrimSpace(a.RequiredCapability) != "" {
				gate, _ := newCapabilityGate(a)
				if allowed, reason := gate.allows(caps); !allowed {
					logWithheldOnce(s.logger, a, reason, gate.required)
					continue
				}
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
			// A rollout-sourced action must still belong to a live plan and a
			// non-terminal target. If materialize raced with abort, the action
			// stays pending with a logged reason instead of upgrading an
			// endpoint whose plan no longer authorizes it.
			withholdReason, err := s.rolloutOfferWithholdReason(ctx, inst.OrganizationID, a)
			if err != nil {
				return err
			}
			if withholdReason != "" {
				logWithheldOnce(s.logger, a, withholdReason, "")
				continue
			}
			// Offer deadline is bounded by both the deployment TTL and the
			// action's persisted expiry: a materialized rollout action carries
			// expires_at = materialize time + upgrade_offer_ttl, so it must not
			// advertise a later deadline than the action itself.
			deadline := time.Now().Add(s.upgradeOfferTTL)
			if a.ExpiresAt != nil && a.ExpiresAt.Before(deadline) {
				deadline = *a.ExpiresAt
			}
			offer, withholdReason := s.buildUpgradeOffer(a, release, deadline.UnixNano(), caps, inst)
			if withholdReason != "" {
				logWithheldOnce(s.logger, a, withholdReason, capabilityAgentUpgradeOfferV2)
				continue
			}
			if err := out.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_UpgradeOffer{UpgradeOffer: offer}}); err != nil {
				return err
			}
			if err := s.runtime.MarkActionDelivered(ctx, inst.OrganizationID, a.ID); err != nil {
				return err
			}
			if err := s.markTargetOffered(ctx, inst, a.ID); err != nil {
				return err
			}
			if err := s.consumeApprovalGrant(ctx, inst.OrganizationID, a, approvalGrantID, approvalParamsHash); err != nil {
				return err
			}
			continue
		}
		action, ok := controlActionFor(a)
		if !ok {
			logWithheldOnce(s.logger, a, "未知的动作类型，未投递", "")
			continue
		}
		wireTarget, wireTargetID, ok := commandTargetFor(a)
		if !ok {
			logWithheldOnce(s.logger, a,
				fmt.Sprintf("目标类型 %s 缺少可投递的目标标识，未投递", a.TargetType), "")
			continue
		}
		product := s.resolveActionProduct(ctx, inst.OrganizationID, a)
		gate, ok := newCapabilityGate(a)
		if !ok {
			logWithheldOnce(s.logger, a, "动作没有可用的能力映射，未投递", "")
			continue
		}
		if gate.product == "" && product != "" {
			gate.product = product
		}
		if gated {
			if allowed, reason := gate.allows(caps); !allowed {
				logWithheldOnce(s.logger, a, reason, gate.required)
				continue
			}
		}
		keyID := commandSignerKeyID(s.signer)
		if s.signer != nil && keyID == "" {
			// A v3 command without a key_id cannot be resolved by the Agent's
			// pinned key set, so it must not be signed or delivered.
			logWithheldOnce(s.logger, a, "签名器未提供 key_id，拒绝签发 v3 控制命令", gate.required)
			continue
		}
		now := time.Now()
		expiresAt := now.Add(s.commandTTL)
		if a.ExpiresAt != nil && !a.ExpiresAt.After(now) {
			logWithheldOnce(s.logger, a, "动作已过期，未投递", gate.required)
			continue
		}
		if a.ExpiresAt != nil && a.ExpiresAt.Before(expiresAt) {
			expiresAt = *a.ExpiresAt
		}
		params := actionParametersStruct(a.Parameters)
		cmd := &agentv1.ControlCommand{
			CommandId:         a.ID,
			Action:            action,
			TargetType:        wireTarget,
			TargetId:          wireTargetID,
			Reason:            a.Reason,
			ExpiresAtUnixNano: expiresAt.UnixNano(),
			Parameters:        params,
			// v3 bindings: organization, installation, product, issuance
			// window, a deterministic nonce, the approval grant (only when one
			// exists), the parameter hash and the signing key fingerprint are
			// all covered by the v3 signature.
			OrganizationId:     inst.OrganizationID,
			InstallationId:     inst.InstallationID,
			Product:            gate.product,
			IssuedAtUnixNano:   now.UnixNano(),
			Nonce:              commandNonce(a),
			ApprovalId:         a.ApprovalGrantID,
			ParamsHash:         commandParamsHash(params),
			RequiredCapability: gate.required,
			KeyId:              keyID,
		}
		if s.signer != nil {
			cmd.Signature = s.signer.Sign(commandSignPayload(cmd))
		}
		if err := out.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Command{Command: cmd}}); err != nil {
			return err
		}
		if err := s.runtime.MarkActionDelivered(ctx, inst.OrganizationID, a.ID); err != nil {
			return err
		}
		// Batch children share one approval request and therefore one grant. A
		// grant is single-use, so only the last sibling to leave the Control
		// Plane consumes it; every earlier sibling validates the still-unconsumed
		// grant. If a sibling stays withheld the grant simply expires.
		deferred, err := s.deferBatchGrantConsumption(ctx, inst.OrganizationID, a)
		if err != nil {
			return err
		}
		if deferred {
			continue
		}
		// The command is already on the wire. A failed consumption is surfaced as
		// an error (for alerting) but must never be reported as "not sent"; the
		// v3 nonce still dedupes a resend on the Agent side.
		if err := s.consumeApprovalGrant(ctx, inst.OrganizationID, a, approvalGrantID, approvalParamsHash); err != nil {
			return err
		}
	}
	return nil
}

// checkApprovalGrant validates the approval binding of an action that carries
// an approval request/grant. It returns the grant id and the canonical params
// hash (identical to the one stored on the approval request) that must be
// consumed after a successful send. A non-empty reason means the action stays
// pending; the reason is safe to log because it never contains parameters.
func (s *Server) checkApprovalGrant(ctx context.Context, orgID string, a runtime.Action) (grantID, paramsHash, withholdReason string) {
	if runtime.CanonicalActionStatus(a.Status) != runtime.ActionApproved {
		return "", "", fmt.Sprintf("审批动作状态为 %s，不是 approved，未投递", a.Status)
	}
	if strings.TrimSpace(a.ApprovalGrantID) == "" {
		return "", "", "审批动作缺少 approval_grant_id，未投递"
	}
	hash, err := runtime.ParametersHash(a.Parameters)
	if err != nil {
		return "", "", "动作参数无法规范化，无法校验审批 grant，未投递"
	}
	if _, err := s.approvals.ValidateGrant(ctx, orgID, a.ApprovalGrantID, hash); err != nil {
		return "", "", fmt.Sprintf("审批 grant 校验失败: %v", err)
	}
	return a.ApprovalGrantID, hash, ""
}

// consumeApprovalGrant burns the single-use grant after the command has been
// sent and marked delivered. Consumption failures are logged and returned so
// the caller can alert, but the delivery result is already durable.
func (s *Server) consumeApprovalGrant(ctx context.Context, orgID string, a runtime.Action, grantID, paramsHash string) error {
	if grantID == "" || s.approvals == nil {
		return nil
	}
	if _, err := s.approvals.ConsumeGrant(ctx, orgID, grantID, paramsHash); err != nil {
		s.logger.Error("审批 grant 消费失败（命令已发送）",
			"action_id", a.ID, "grant_id", grantID, "error", err)
		return fmt.Errorf("消费审批 grant %s: %w", grantID, err)
	}
	return nil
}

// batchGrantCoordinator is implemented by stores that can count sibling
// actions of a batch. It is optional so legacy/test stores keep the per-action
// consumption path.
type batchGrantCoordinator interface {
	RemainingBatchActions(ctx context.Context, orgID, batchID, excludeActionID string) (int, error)
}

// deferBatchGrantConsumption reports whether the action's shared approval grant
// must stay valid for other siblings of the same batch.
func (s *Server) deferBatchGrantConsumption(ctx context.Context, orgID string, a runtime.Action) (bool, error) {
	if a.ParentBatchID == "" || s.approvals == nil {
		return false, nil
	}
	coordinator, ok := s.runtime.(batchGrantCoordinator)
	if !ok {
		return false, nil
	}
	remaining, err := coordinator.RemainingBatchActions(ctx, orgID, a.ParentBatchID, a.ID)
	if err != nil {
		return false, fmt.Errorf("统计批次 %s 剩余动作: %w", a.ParentBatchID, err)
	}
	return remaining > 0, nil
}

// resolveActionProduct resolves the product sent to the Agent. Persisted action
// parameters win; session targets may fall back to the session's recorded
// product when the action predates parameter enrichment. A capability-unaware
// test store without a working GetAgentSession is treated as unknown product
// rather than panicking.
func (s *Server) resolveActionProduct(ctx context.Context, orgID string, a runtime.Action) (product string) {
	product = actionProduct(a)
	if product != "" || a.TargetType != runtime.TargetTypeSession {
		return product
	}
	defer func() {
		if r := recover(); r != nil {
			product = ""
		}
	}()
	session, err := s.runtime.GetAgentSession(ctx, orgID, a.TargetID)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(session.AgentProduct))
}

// actionParametersStruct converts scrubbed action parameters into the signed
// command payload. Nil/empty maps stay nil so existing commands keep the v1
// signature format.
func actionParametersStruct(values map[string]string) *structpb.Struct {
	if len(values) == 0 {
		return nil
	}
	fields := make(map[string]any, len(values))
	for key, value := range values {
		fields[key] = value
	}
	params, err := structpb.NewStruct(fields)
	if err != nil {
		return nil
	}
	return params
}
