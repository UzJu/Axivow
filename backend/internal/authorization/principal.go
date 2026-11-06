package authorization

// PrincipalKind 是调用方的身份类别。
type PrincipalKind string

const (
	// PrincipalUser 是控制台人类用户，授权依据是服务端 RBAC 角色。
	PrincipalUser PrincipalKind = "user"
	// PrincipalAgent 是端点 Agent（安装实例），授权依据是显式 token scope。
	PrincipalAgent PrincipalKind = "agent"
	// PrincipalSystem 是 Backend 内部受信任进程（Worker、后台任务）。
	// 它跳过 RBAC/scope 检查，但仍受组织边界、目标归属、能力门禁和审批约束。
	PrincipalSystem PrincipalKind = "system"
)

// Principal 是已认证的调用方。字段按身份类别填充：User 使用 UserID/Role，
// Agent 使用 AgentID/InstallationID/EndpointID/Product/Scopes，System 只要求 OrgID。
//
// Principal 不包含检测结论、finding 或 verdict。授权只回答“谁可以对什么做什么”，
// 检测结果不能作为 allow 的依据。
type Principal struct {
	Kind           PrincipalKind
	OrgID          string
	UserID         string
	AgentID        string
	InstallationID string
	EndpointID     string
	Product        string
	Role           string
	// Scopes 是 Agent token 的显式动作授权（例如 "runtime:kill_session"）。
	// 只做精确匹配，不支持通配符；空切片表示没有动作 scope。
	Scopes []string
	// ParentAgentID 是发起委派的父 Agent 实例标识；为空表示该 principal 不是
	// 通过子委派获得的权限。仅用于与 DelegationID 对应的委派记录交叉校验。
	ParentAgentID string
	// DelegationID 非空时，Evaluator 会在组织/RBAC 之后额外校验该委派仍然
	// 有效且覆盖动作与资源；委派无效一律拒绝，不能回退到父级权限。
	DelegationID string
}

// hasScope 报告 Agent principal 是否被显式授予 action。
func (p Principal) hasScope(action Action) bool {
	for _, scope := range p.Scopes {
		if scope == string(action) {
			return true
		}
	}
	return false
}
