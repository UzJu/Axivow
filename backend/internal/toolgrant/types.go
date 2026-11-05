// Package toolgrant 实现工具与数据动作的执行前授权（计划 19 的 4.1.1）。
//
// 授权只回答“哪个 principal 可以在什么资源上执行哪个动作”，不读取检测
// 结论、risk score 或模型建议。检测结果只能影响告警与审计，不能改变这里的
// 判定。ToolGrant 匹配失败时的默认策略见 Authorize：低风险只读工具有内置
// allow 集合，其余工具返回 require_approval，而不是声称全局 deny-by-default。
package toolgrant

import "time"

// Action 是 ToolGrant 覆盖的动作类别。它刻意不携带产品专属工具语义；
// adapter 负责把产品工具名映射到通用动作。
type Action string

const (
	ActionExecute Action = "execute"
	ActionRead    Action = "read"
	ActionWrite   Action = "write"
	ActionNetwork Action = "network"
)

// Valid reports whether a is a persisted/supported action.
func (a Action) Valid() bool {
	switch a {
	case ActionExecute, ActionRead, ActionWrite, ActionNetwork:
		return true
	default:
		return false
	}
}

// PrincipalType 是 grant 绑定的身份类别。
type PrincipalType string

const (
	PrincipalAgent  PrincipalType = "agent"
	PrincipalUser   PrincipalType = "user"
	PrincipalSystem PrincipalType = "system"
)

// Valid reports whether t is a supported principal type.
func (t PrincipalType) Valid() bool {
	switch t {
	case PrincipalAgent, PrincipalUser, PrincipalSystem:
		return true
	default:
		return false
	}
}

// Principal 是 grant 的持有者。Agent 使用 installation id；user 使用用户 id；
// system 使用后台进程标识。ToolGrant 不绑定 endpoint，endpoint 边界由调用方
// 的认证上下文保证。
type Principal struct {
	Type PrincipalType
	ID   string
}

// Source 记录 grant 的来源。builtin_safe 只用于内置只读工具策略产生的
// 审计说明，不会作为数据库 grant 的创建来源。
type Source string

const (
	SourcePolicy      Source = "policy"
	SourceApproval    Source = "approval"
	SourceBuiltinSafe Source = "builtin_safe"
)

// Valid reports whether s is a supported grant source.
func (s Source) Valid() bool {
	switch s {
	case SourcePolicy, SourceApproval, SourceBuiltinSafe:
		return true
	default:
		return false
	}
}

// GrantEffect 是 grant 本身的效果。deny 表示显式拒绝，优先于 allow。
type GrantEffect string

const (
	EffectAllow GrantEffect = "allow"
	EffectDeny  GrantEffect = "deny"
)

// Valid reports whether e is a supported grant effect.
func (e GrantEffect) Valid() bool {
	return e == EffectAllow || e == EffectDeny
}

// DecisionEffect 是单次授权的判定结果。
type DecisionEffect string

const (
	DecisionAllow           DecisionEffect = "allow"
	DecisionDeny            DecisionEffect = "deny"
	DecisionRequireApproval DecisionEffect = "require_approval"
)

// Reason codes are stable, machine-readable explanations. They are not detection
// findings and must not be treated as risk verdicts.
const (
	ReasonGrantMatched             = "grant_matched"
	ReasonGrantRequiresApproval    = "grant_requires_approval"
	ReasonExplicitDeny             = "explicit_deny"
	ReasonActionNotAllowed         = "action_not_allowed"
	ReasonScopeMismatch            = "resource_scope_mismatch"
	ReasonGrantExpired             = "grant_expired"
	ReasonGrantRevoked             = "grant_revoked"
	ReasonLowRiskReadOnly          = "low_risk_read_only"
	ReasonHighRiskNoGrant          = "high_risk_no_grant"
	ReasonUnknownToolNoGrant       = "unknown_tool_no_grant"
	ReasonAuthorizationUnavailable = "authorization_unavailable"
)

// ResourceScope 是 grant 允许访问的资源集合。每个非空维度都必须与请求
// 资源匹配；空维度表示该维度不限制。路径支持精确匹配，或以 "/" 结尾的
// 目录前缀匹配。host 与 data_class 匹配不区分大小写。
type ResourceScope struct {
	Paths       []string `json:"paths,omitempty"`
	Hosts       []string `json:"hosts,omitempty"`
	AssetIDs    []string `json:"asset_ids,omitempty"`
	DataClasses []string `json:"data_classes,omitempty"`
}

// Empty reports whether the scope restricts nothing.
func (s ResourceScope) Empty() bool {
	return len(s.Paths) == 0 && len(s.Hosts) == 0 && len(s.AssetIDs) == 0 && len(s.DataClasses) == 0
}

// Resource 是一次授权请求涉及的资源。未提供的维度为空；若 grant 收窄了
// 某个维度而请求未提供对应值，则视为不匹配（fail-closed）。
type Resource struct {
	Paths       []string `json:"paths,omitempty"`
	Hosts       []string `json:"hosts,omitempty"`
	AssetIDs    []string `json:"asset_ids,omitempty"`
	DataClasses []string `json:"data_classes,omitempty"`
}

// Constraints 是 grant 附带的执行约束。MaxCalls 尚未实现计数，领域层会拒绝
// 非零值，不会返回一个无法执行的“限制”。MaxBytes/TTLSeconds 为 0 表示不限。
type Constraints struct {
	MaxBytes         int64 `json:"max_bytes,omitempty"`
	TTLSeconds       int   `json:"ttl_seconds,omitempty"`
	ApprovalRequired bool  `json:"approval_required,omitempty"`
	MaxCalls         int   `json:"max_calls,omitempty"`
}

// Grant 是一条工具/数据授权记录。
type Grant struct {
	ID             string
	OrganizationID string
	Principal      Principal
	Product        string
	ToolPattern    string
	AllowedActions []Action
	Effect         GrantEffect
	ResourceScope  ResourceScope
	Constraints    Constraints
	Source         Source
	ExpiresAt      *time.Time
	RevokedAt      *time.Time
	CreatedBy      string
	CreatedAt      time.Time
}

// Active reports whether the grant has not expired and has not been revoked.
func (g Grant) Active(now time.Time) bool {
	if g.RevokedAt != nil {
		return false
	}
	return g.ExpiresAt == nil || g.ExpiresAt.After(now)
}

// AuthorizeRequest 是 Agent 在同步控制点发起的工具/数据动作授权请求。
// ParamsHash 只绑定规范化参数摘要；完整参数不进入授权层或审计正文。
type AuthorizeRequest struct {
	ToolName        string
	Action          Action
	ParamsHash      string
	Resource        Resource
	NativeSessionID string
	Product         string
}

// Decision 是授权结果。GrantID 为空表示没有匹配到 grant（包括内置只读
// 策略或默认 require_approval 路径）。
type Decision struct {
	Effect      DecisionEffect
	ReasonCode  string
	GrantID     string
	Constraints Constraints
}

// CreateInput 是创建 grant 的领域输入。Effect 为空时默认 allow；Source 为空
// 时默认 policy。
type CreateInput struct {
	Principal      Principal
	Product        string
	ToolPattern    string
	AllowedActions []Action
	Effect         GrantEffect
	ResourceScope  ResourceScope
	Constraints    Constraints
	Source         Source
	ExpiresAt      *time.Time
}

// ListFilter 是 grant 列表过滤条件。ActiveOnly 只返回未过期、未撤销的记录。
type ListFilter struct {
	PrincipalType PrincipalType
	PrincipalID   string
	Product       string
	ToolPattern   string
	Source        Source
	ActiveOnly    bool
	Cursor        string
	Limit         int
}
