package authorization

// PrincipalKind 是调用方的身份类别。
type PrincipalKind string

const (
	// PrincipalUser 是控制台人类用户，授权依据是服务端 RBAC 角色。
	PrincipalUser PrincipalKind = "user"
	// PrincipalAgent 是端点 Agent（安装实例），授权依据是显式 token scope。
	PrincipalAgent PrincipalKind = "agent"
	// PrincipalSystem 是 Backend 内部受信任进程（Worker、后台任务）。
	// 它跳过 RBAC/scope 检查，但仍受组织边界、目标归属和能力门禁约束。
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
	// Permissions 是人类用户的角色权限集合，认证时从数据库加载。
	// nil 表示调用方未提供，判定器回退到内置角色矩阵（兼容旧调用与测试）；
	// 非 nil 空切片表示该角色没有任何权限。
	Permissions []string
	// Scopes 是 Agent token 的显式动作授权（例如 "runtime:kill_session"）。
	// 只做精确匹配，不支持通配符；空切片表示没有动作 scope。
	Scopes []string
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

// hasPermission 报告显式权限集合是否包含 perm。
func hasPermission(permissions []string, perm string) bool {
	for _, granted := range permissions {
		if granted == perm {
			return true
		}
	}
	return false
}
