// Package authorization 是运行时保护的纯领域授权判定器，回答
// “谁可以对什么做什么”。
//
// 本包刻意不读取 detection findings、judgment verdict、风险分数或模型建议：
// 检测结论不是授权输入，任何 finding 都不能把 deny 变成 allow。判定只依赖
// 已认证 principal、组织边界、服务端 RBAC 或 Agent token scope、目标归属、
// 端点能力状态和动作的静态风险等级。
//
// 判定顺序固定为：
//  1. 认证与组织边界：Principal.OrgID 必须等于 Resource.OwnerOrgID，空组织直接 deny；
//  2. 人类 RBAC（Action 到 identity permission 的映射）或 Agent 显式 scope；
//  3. 若 Principal 声明 DelegationID，委派链必须仍有效且覆盖本次动作/资源
//     （见 delegation.go）；无效委派一律 deny，不能回退到父级权限；
//  4. 目标存在、属于本组织、可投递（EndpointLookup/SessionLookup/ActionLookup）；
//  5. 目标端点 capability 必须为 supported；unknown/pending_review/缺失都 deny；
//  6. 高风险动作返回 require_approval 及 Obligations；
//  7. 未注册 Action 一律 deny。
package authorization

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// ErrNotFound 由 lookup 实现返回，表示目标不存在或不在给定组织内。
// 其他错误一律按 lookup 失败处理并 deny（fail closed）。
var ErrNotFound = errors.New("authorization: target not found")

// Effect 是授权判定结果。
type Effect string

const (
	EffectAllow           Effect = "allow"
	EffectDeny            Effect = "deny"
	EffectRequireApproval Effect = "require_approval"
)

// ReasonCode 是稳定、可审计的判定原因。调用方可以据此映射 HTTP/gRPC 错误，
// 但不得把 reason code 当作业务规则重新解释。
const (
	ReasonAllowed                 = "allowed"
	ReasonApprovalRequired        = "approval_required"
	ReasonOrgMissing              = "org_missing"
	ReasonOrgMismatch             = "org_mismatch"
	ReasonPrincipalKindUnknown    = "principal_kind_unknown"
	ReasonUnknownAction           = "unknown_action"
	ReasonPermissionDenied        = "permission_denied"
	ReasonAgentScopeMissing       = "agent_scope_missing"
	ReasonAgentScopeDenied        = "agent_scope_denied"
	ReasonAgentEndpointMismatch   = "agent_endpoint_mismatch"
	ReasonResourceTypeMismatch    = "resource_type_mismatch"
	ReasonResourceNotFound        = "resource_not_found"
	ReasonResourceCrossOrg        = "resource_cross_org"
	ReasonLookupUnavailable       = "lookup_unavailable"
	ReasonLookupFailed            = "lookup_failed"
	ReasonCapabilityUnknown       = "capability_unknown"
	ReasonCapabilityUnsupported   = "capability_unsupported"
	ReasonCapabilityPendingReview = "capability_pending_review"
	ReasonDelegationInvalid       = "delegation_invalid"
	ReasonDelegationExpired       = "delegation_expired"
	ReasonDelegationRevoked       = "delegation_revoked"
	ReasonDelegationScopeExceeded = "delegation_scope_exceeded"
)

// Obligation 是 allow/require_approval 时必须满足的附加约束。
type Obligation struct {
	// RequiredCapability 是下发前 Agent 必须报告为 supported 的能力键。
	RequiredCapability string
	// RequiredApprovals 是审批人数（0 表示无需审批）。
	RequiredApprovals int
	// ApproverRole 是允许审批的内置角色；审批人还须具备 approvals:grant。
	ApproverRole string
	// MaxTTL 是审批 grant 的最长有效期。
	MaxTTL time.Duration
	// Scope 是被约束的目标标识（"type:id"），不包含工作负载内容。
	Scope []string
	// AuditRequired 表示该判定结果必须写入审计账本。
	AuditRequired bool
}

// Decision 是一次授权判定的结果。Obligations 只对 allow/require_approval 有意义。
type Decision struct {
	Effect      Effect
	ReasonCode  string
	Obligations []Obligation
}

// EndpointInfo 是 EndpointLookup 返回的授权必需字段。
type EndpointInfo struct {
	OrgID string
	// Capabilities 是端点上报的能力矩阵：capability key -> state。
	Capabilities map[string]string
}

// InstallationInfo 是安装实例的归属信息。
type InstallationInfo struct {
	OrgID        string
	EndpointID   string
	Capabilities map[string]string
}

// SessionInfo 是会话归属；Capability 检查需要 EndpointID。
type SessionInfo struct {
	OrgID      string
	EndpointID string
}

// ActionInfo 是既有控制动作的归属与原始目标，用于恢复动作的能力解析。
type ActionInfo struct {
	OrgID      string
	TargetType ResourceType
	TargetID   string
}

// EndpointLookup 提供端点与安装实例的归属及能力状态。实现必须按组织过滤，
// 不存在或跨组织时返回 ErrNotFound。
type EndpointLookup interface {
	LookupEndpoint(ctx context.Context, endpointID string) (EndpointInfo, error)
	LookupInstallation(ctx context.Context, installationID string) (InstallationInfo, error)
}

// SessionLookup 提供会话归属。不存在或跨组织时返回 ErrNotFound。
type SessionLookup interface {
	LookupSession(ctx context.Context, sessionID string) (SessionInfo, error)
}

// ActionLookup 提供控制动作归属。不存在或跨组织时返回 ErrNotFound。
type ActionLookup interface {
	LookupAction(ctx context.Context, actionID string) (ActionInfo, error)
}

// Evaluator 是授权判定器。lookup 由外层装配注入；判定本身不访问存储。
type Evaluator struct {
	endpoints   EndpointLookup
	sessions    SessionLookup
	actions     ActionLookup
	delegations DelegationLookup
}

// NewEvaluator 构造判定器。任一 lookup 可以为 nil：只有动作真正需要该
// lookup 时才会 deny lookup_unavailable。
func NewEvaluator(endpoints EndpointLookup, sessions SessionLookup, actions ActionLookup) *Evaluator {
	return &Evaluator{endpoints: endpoints, sessions: sessions, actions: actions}
}

// Evaluate 按固定顺序判定 principal 是否可以对 resource 执行 action。
// 返回值永远不是零值；任何未明确允许的路径都返回 deny。
func (e *Evaluator) Evaluate(ctx context.Context, principal Principal, action Action, resource Resource) Decision {
	// 1. 认证与组织边界。
	if principal.OrgID == "" || resource.OwnerOrgID == "" {
		return deny(ReasonOrgMissing)
	}
	if principal.OrgID != resource.OwnerOrgID {
		return deny(ReasonOrgMismatch)
	}

	spec, ok := actionSpecs[action]
	if !ok {
		return deny(ReasonUnknownAction)
	}

	// 2. 人类 RBAC / Agent token scope。
	switch principal.Kind {
	case PrincipalUser:
		if !identity.HasPermission(principal.Role, spec.permission) {
			return deny(ReasonPermissionDenied)
		}
	case PrincipalAgent:
		// 空 scope 只保留既有事件上报/研判通道（不在本判定器内），
		// 不允许任何 tool/data/control 动作。
		if len(principal.Scopes) == 0 {
			return deny(ReasonAgentScopeMissing)
		}
		if !principal.hasScope(action) {
			return deny(ReasonAgentScopeDenied)
		}
	case PrincipalSystem:
		// Backend 内部受信任进程：跳过 RBAC/scope，但仍受后续边界约束。
	default:
		return deny(ReasonPrincipalKindUnknown)
	}

	// 3. 委派链：仅当 principal 声明 DelegationID 时生效；无委派路径不变。
	if principal.DelegationID != "" {
		if d := e.delegationDecision(ctx, principal, action, resource); d != nil {
			return *d
		}
	}

	// 4. 目标存在、归属与可投递性。
	state, d := e.checkTarget(ctx, principal, resource, spec)
	if d != nil {
		return *d
	}

	// 5. 端点能力门禁。
	if d := capabilityDenial(state, spec.requiredCapability); d != nil {
		return *d
	}

	// 6. 静态风险等级 / 7. deny-by-default 之外的动作。
	return decide(spec, resource)
}

type targetState struct {
	endpointID      string
	capabilities    map[string]string
	hasCapabilities bool
}

func (e *Evaluator) checkTarget(ctx context.Context, principal Principal, resource Resource, spec actionSpec) (targetState, *Decision) {
	var state targetState
	if spec.resourceType != "" && resource.Type != spec.resourceType {
		return state, decisionPtr(deny(ReasonResourceTypeMismatch))
	}

	switch resource.Type {
	case ResourceEndpoint:
		info, d := e.endpointInfo(ctx, principal.OrgID, resource.ID)
		if d != nil {
			return state, d
		}
		state.endpointID = resource.ID
		state.capabilities = info.Capabilities
		state.hasCapabilities = true
	case ResourceAgentInstallation:
		info, d := e.installationInfo(ctx, principal.OrgID, resource.ID)
		if d != nil {
			return state, d
		}
		state.endpointID = info.EndpointID
		state.capabilities = info.Capabilities
		state.hasCapabilities = true
	case ResourceSession:
		info, d := e.sessionInfo(ctx, principal.OrgID, resource.ID)
		if d != nil {
			return state, d
		}
		state.endpointID = info.EndpointID
		if spec.requiredCapability != "" {
			ep, d := e.endpointInfo(ctx, principal.OrgID, info.EndpointID)
			if d != nil {
				return state, d
			}
			state.capabilities = ep.Capabilities
			state.hasCapabilities = true
		}
	case ResourceControlAction:
		info, d := e.actionInfo(ctx, principal.OrgID, resource.ID)
		if d != nil {
			return state, d
		}
		if spec.requiredCapability != "" {
			if d := e.resolveActionTarget(ctx, principal.OrgID, info, &state); d != nil {
				return state, d
			}
		}
	case ResourceTool:
		// Agent 发起的工具执行必须能解析到本组织的端点；人类发起的工具授权
		// 由 ToolGrant 约束，不在这里解析端点。
		if principal.Kind == PrincipalAgent && principal.EndpointID != "" {
			if _, d := e.endpointInfo(ctx, principal.OrgID, principal.EndpointID); d != nil {
				return state, d
			}
			state.endpointID = principal.EndpointID
		}
	}

	// Agent 只能操作绑定到自己的端点。人类/系统 principal 无此约束。
	if principal.Kind == PrincipalAgent && principal.EndpointID != "" &&
		state.endpointID != "" && principal.EndpointID != state.endpointID {
		return state, decisionPtr(deny(ReasonAgentEndpointMismatch))
	}
	return state, nil
}

func (e *Evaluator) resolveActionTarget(ctx context.Context, orgID string, info ActionInfo, state *targetState) *Decision {
	switch info.TargetType {
	case ResourceEndpoint:
		ep, d := e.endpointInfo(ctx, orgID, info.TargetID)
		if d != nil {
			return d
		}
		state.endpointID = info.TargetID
		state.capabilities = ep.Capabilities
		state.hasCapabilities = true
	case ResourceAgentInstallation:
		inst, d := e.installationInfo(ctx, orgID, info.TargetID)
		if d != nil {
			return d
		}
		state.endpointID = inst.EndpointID
		state.capabilities = inst.Capabilities
		state.hasCapabilities = true
	case ResourceSession:
		sess, d := e.sessionInfo(ctx, orgID, info.TargetID)
		if d != nil {
			return d
		}
		ep, d := e.endpointInfo(ctx, orgID, sess.EndpointID)
		if d != nil {
			return d
		}
		state.endpointID = sess.EndpointID
		state.capabilities = ep.Capabilities
		state.hasCapabilities = true
	}
	// 其他目标类型没有可解析的端点能力，capabilityDenial 会按 unknown 拒绝。
	return nil
}

func (e *Evaluator) endpointInfo(ctx context.Context, orgID, endpointID string) (EndpointInfo, *Decision) {
	if e == nil || e.endpoints == nil {
		return EndpointInfo{}, decisionPtr(deny(ReasonLookupUnavailable))
	}
	info, err := e.endpoints.LookupEndpoint(ctx, endpointID)
	if err != nil {
		return EndpointInfo{}, decisionPtr(deny(lookupReason(err)))
	}
	if info.OrgID != orgID {
		return EndpointInfo{}, decisionPtr(deny(ReasonResourceCrossOrg))
	}
	return info, nil
}

func (e *Evaluator) installationInfo(ctx context.Context, orgID, installationID string) (InstallationInfo, *Decision) {
	if e == nil || e.endpoints == nil {
		return InstallationInfo{}, decisionPtr(deny(ReasonLookupUnavailable))
	}
	info, err := e.endpoints.LookupInstallation(ctx, installationID)
	if err != nil {
		return InstallationInfo{}, decisionPtr(deny(lookupReason(err)))
	}
	if info.OrgID != orgID {
		return InstallationInfo{}, decisionPtr(deny(ReasonResourceCrossOrg))
	}
	return info, nil
}

func (e *Evaluator) sessionInfo(ctx context.Context, orgID, sessionID string) (SessionInfo, *Decision) {
	if e == nil || e.sessions == nil {
		return SessionInfo{}, decisionPtr(deny(ReasonLookupUnavailable))
	}
	info, err := e.sessions.LookupSession(ctx, sessionID)
	if err != nil {
		return SessionInfo{}, decisionPtr(deny(lookupReason(err)))
	}
	if info.OrgID != orgID {
		return SessionInfo{}, decisionPtr(deny(ReasonResourceCrossOrg))
	}
	return info, nil
}

func (e *Evaluator) actionInfo(ctx context.Context, orgID, actionID string) (ActionInfo, *Decision) {
	if e == nil || e.actions == nil {
		return ActionInfo{}, decisionPtr(deny(ReasonLookupUnavailable))
	}
	info, err := e.actions.LookupAction(ctx, actionID)
	if err != nil {
		return ActionInfo{}, decisionPtr(deny(lookupReason(err)))
	}
	if info.OrgID != orgID {
		return ActionInfo{}, decisionPtr(deny(ReasonResourceCrossOrg))
	}
	return info, nil
}

// capabilityDenial 只接受精确的 supported。unknown、缺失、pending_review、
// unsupported、planned、failed、permission_denied 都拒绝；pending_review
// 绝不能被当作可阻断。
func capabilityDenial(state targetState, requiredCapability string) *Decision {
	if requiredCapability == "" {
		return nil
	}
	if !state.hasCapabilities {
		return decisionPtr(deny(ReasonCapabilityUnknown))
	}
	switch strings.ToLower(strings.TrimSpace(state.capabilities[requiredCapability])) {
	case "supported":
		return nil
	case "pending_review":
		return decisionPtr(deny(ReasonCapabilityPendingReview))
	case "", "unknown", "unspecified":
		return decisionPtr(deny(ReasonCapabilityUnknown))
	default:
		return decisionPtr(deny(ReasonCapabilityUnsupported))
	}
}

func decide(spec actionSpec, resource Resource) Decision {
	if spec.requiredApprovals > 0 {
		return Decision{
			Effect:     EffectRequireApproval,
			ReasonCode: ReasonApprovalRequired,
			Obligations: []Obligation{{
				RequiredCapability: spec.requiredCapability,
				RequiredApprovals:  spec.requiredApprovals,
				ApproverRole:       spec.approverRole,
				MaxTTL:             ApprovalGrantTTL,
				Scope:              scopeFor(resource),
				AuditRequired:      true,
			}},
		}
	}

	decision := Decision{Effect: EffectAllow, ReasonCode: ReasonAllowed}
	switch {
	case spec.issueGrant:
		decision.Obligations = []Obligation{{
			MaxTTL:        ApprovalGrantTTL,
			Scope:         scopeFor(resource),
			AuditRequired: true,
		}}
	case spec.auditRequired:
		decision.Obligations = []Obligation{{
			Scope:         scopeFor(resource),
			AuditRequired: true,
		}}
	}
	return decision
}

func lookupReason(err error) string {
	if errors.Is(err, ErrNotFound) {
		return ReasonResourceNotFound
	}
	return ReasonLookupFailed
}

func deny(reason string) Decision {
	return Decision{Effect: EffectDeny, ReasonCode: reason}
}

func decisionPtr(d Decision) *Decision {
	return &d
}
