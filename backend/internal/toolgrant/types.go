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
	// ActionDataRead 是数据读取动作（文件、记录、资产内容）。它与 read 互通：
	// 任一侧的 grant 都能授权另一个动作，避免 adapter 分类差异造成隐性拒绝。
	ActionDataRead Action = "data:read"
	// ActionDataEgress 是数据外发动作（出站 URL、host、网络请求）。它与
	// network 互通；外发没有 grant 时一律 require_approval。
	ActionDataEgress Action = "data:egress"
)

// Valid reports whether a is a persisted/supported action.
func (a Action) Valid() bool {
	switch a {
	case ActionExecute, ActionRead, ActionWrite, ActionNetwork, ActionDataRead, ActionDataEgress:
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
	// ReasonPathIdentityUnverified 表示带路径范围的 grant 无法使用：请求缺少
	// 已解析的路径证据，或路径形式非法（残留 . / ..、相对路径、通配、设备路径）。
	ReasonPathIdentityUnverified = "path_identity_unverified"
	ReasonGrantExpired             = "grant_expired"
	ReasonGrantRevoked             = "grant_revoked"
	// ReasonGrantTTLInvalid 表示 grant 的 constraints.ttl_seconds 是非法旧值。
	// 这种记录不会被当作“无 TTL 限制”使用，必须复核或重新批准。
	ReasonGrantTTLInvalid          = "grant_ttl_invalid"
	ReasonLowRiskReadOnly          = "low_risk_read_only"
	ReasonHighRiskNoGrant          = "high_risk_no_grant"
	ReasonUnknownToolNoGrant       = "unknown_tool_no_grant"
	ReasonDataEgressNoGrant        = "data_egress_no_grant"
	ReasonSensitiveDataNoGrant     = "sensitive_data_no_grant"
	ReasonAuthorizationUnavailable = "authorization_unavailable"
)

// ResourceScope 是 grant 允许访问的资源集合。每个非空维度都必须与请求
// 资源匹配；空维度表示该维度不限制。路径支持精确匹配，或以 "/" 结尾的
// 目录前缀匹配。host 与 data_class 匹配不区分大小写。
//
// DataClasses 只作为标签使用：来源是 Agent 在 resource_json 中提供的
// DLP/工具参数分类（credential、personal、secret、source_code 等）。授权层
// 不读取检测 findings，也不会因为某个分类自动推断风险结论；分类只参与
// scope 匹配和无 grant 时的敏感数据策略（credential/secret 读取需要审批）。
type ResourceScope struct {
	Paths       []string `json:"paths,omitempty"`
	Hosts       []string `json:"hosts,omitempty"`
	AssetIDs    []string `json:"asset_ids,omitempty"`
	DataClasses []string `json:"data_classes,omitempty"`
	// PathStyle 声明 Paths 的绝对路径风格（posix/windows）。为空时按每个
	// 路径的形式推断；混合或无法推断的历史范围不参与路径匹配，也不会被
	// 擅自放宽。
	PathStyle string `json:"path_style,omitempty"`
}

// Empty reports whether the scope restricts nothing.
func (s ResourceScope) Empty() bool {
	return len(s.Paths) == 0 && len(s.Hosts) == 0 && len(s.AssetIDs) == 0 && len(s.DataClasses) == 0
}

// Resource 是一次授权请求涉及的资源。未提供的维度为空；若 grant 收窄了
// 某个维度而请求未提供对应值，则视为不匹配（fail-closed）。
//
// PathStyle/PathResolution 是 Agent/helper 上报的路径证据：Paths 必须是端点
// 已按目标操作系统解析完成的绝对路径。缺少这两个字段（旧 Agent）的请求不
// 能命中带路径范围的 grant，也不会回退到原始字符串前缀比较。
type Resource struct {
	Paths          []string `json:"paths,omitempty"`
	Hosts          []string `json:"hosts,omitempty"`
	AssetIDs       []string `json:"asset_ids,omitempty"`
	DataClasses    []string `json:"data_classes,omitempty"`
	PathStyle      string   `json:"path_style,omitempty"`
	PathResolution string   `json:"path_resolution,omitempty"`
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
	// ParamsHash 非空时把 grant 绑定到一个规范化参数摘要；只有摘要匹配的
	// 请求才能使用该 grant。审批产生的 grant 必须绑定参数摘要。
	ParamsHash string
	// ApprovalRequestID 是产生该 grant 的审批请求；policy grant 为空。
	ApprovalRequestID string
	ExpiresAt         *time.Time
	RevokedAt         *time.Time
	CreatedBy         string
	CreatedAt         time.Time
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
// ToolName 保留产品原始标识（例如 mcp__github__create_issue），授权层会在
// 匹配时使用规范化 MCP 标识，并在 Decision.NormalizedTool 中回报。
type AuthorizeRequest struct {
	ToolName        string
	Action          Action
	ParamsHash      string
	Resource        Resource
	NativeSessionID string
	Product         string
}

// Decision 是授权结果。GrantID 为空表示没有匹配到 grant（包括内置只读
// 策略或默认 require_approval 路径）。NormalizedTool 是规范化后的工具标识
// （MCP 工具为 mcp:<server>/<tool>，其他工具与请求值相同），便于调用方
// 审计和排查；它不改变判定。
type Decision struct {
	Effect         DecisionEffect
	ReasonCode     string
	GrantID        string
	Constraints    Constraints
	NormalizedTool string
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
	// ParamsHash 可选；非空时 grant 只对该参数摘要生效。
	ParamsHash string
	// ApprovalRequestID 由审批通道写入，policy 创建时留空。
	ApprovalRequestID string
}

// ApprovalGrantInput 是把已通过的审批请求落成 ToolGrant 的领域输入。
// ExpiresAt 必须仍然有效，且不会超过 MaxApprovalGrantTTL；超出部分会被
// 截断到 15 分钟，避免审批 grant 变成长期授权。TTLSeconds 与
// constraints.ttl_seconds 同义：从创建时刻起算的有效期，与 ExpiresAt
// 同时存在时取较早者，并继续受 15 分钟上限约束。
type ApprovalGrantInput struct {
	Principal         Principal
	Product           string
	Tool              string
	Action            Action
	ResourceScope     ResourceScope
	ParamsHash        string
	ApprovalRequestID string
	ExpiresAt         *time.Time
	TTLSeconds        int
	CreatedBy         string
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
