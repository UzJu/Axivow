package identity

// Permission codes are the only authorization primitive used by HTTP routes
// and use cases. They are server-enforced and scoped to the deployment
// Organization; the frontend never performs authorization.
const (
	PermModelsRead  = "models:read"
	PermModelsTest  = "models:test"
	PermModelsWrite = "models:write"
	PermUsersRead   = "users:read"
	PermUsersWrite  = "users:write"
	// PermRolesWrite 允许创建、修改、删除自定义角色。内置角色不可变更；
	// 新建自定义角色并分配内置角色仍由 users:write 控制。
	PermRolesWrite = "roles:write"

	// PermReferencesRead 读取跨模块引用目录（模型 Profile、用户、Agent 实例、
	// 端点），只返回选择所需的最小字段。它与各资源的管理权限分离：能写研判
	// 或审计保留的角色需要它来渲染选择器，但不需要读取完整管理配置。
	PermReferencesRead = "references:read"

	PermEndpointsRead   = "endpoints:read"
	PermEndpointsEnroll = "endpoints:enroll"
	PermEndpointsUpdate = "endpoints:update"
	PermEndpointsRevoke = "endpoints:revoke"
	// PermEndpointsDelete 永久删除已撤销或已卸载的终端记录及其派生数据。
	// 与撤销分离：删除不可恢复，端点管理员仍可清理已下线的终端。
	PermEndpointsDelete = "endpoints:delete"

	// PermAgentReleasesWrite 通过控制台上传并发布 Agent 制品。只授予
	// platform_admin；安装器与制品下载仍是公开只读资源，不使用该权限。
	PermAgentReleasesWrite = "agent_releases:write"

	// PermInstallKeysWrite 轮换/吊销组织安装密钥。只授予 platform_admin；
	// 读取安装配置（含密钥）需要 endpoints:enroll。
	PermInstallKeysWrite = "install_keys:write"

	PermAssetsRead        = "assets:read"
	PermAssetsContentRead = "assets:content_read"
	PermAssetsApprove     = "assets:approve"

	PermAssessmentsRun = "assessments:run"

	PermFindingsRead   = "findings:read"
	PermFindingsTriage = "findings:triage"

	PermRuntimeRead          = "runtime:read"
	PermRuntimeReadSensitive = "runtime:read_sensitive"
	PermRuntimeTriage        = "runtime:triage"
	PermRuntimeJudgmentRead  = "runtime:judgment_read"
	PermRuntimeJudgmentRun   = "runtime:judgment_run"
	// PermDlpReveal 允许查看敏感数据事件中被捕获的原文样本；每次查看都会
	// 写入审计。首版只授予 platform_admin。
	PermDlpReveal = "dlp:reveal"

	PermPoliciesRead           = "policies:read"
	PermPoliciesDraft          = "policies:draft"
	PermPoliciesPublishObserve = "policies:publish_observe"
	PermPoliciesPublishBlock   = "policies:publish_block"
	PermPoliciesRollback       = "policies:rollback"

	PermActionsIssue   = "actions:issue"
	PermActionsRead    = "actions:read"
	PermActionsCancel  = "actions:cancel"
	PermActionsRecover = "actions:recover"

	PermAuditRead   = "audit:read"
	PermAuditVerify = "audit:verify"
	PermAuditExport = "audit:export"

	// 系统管理 → OpenAPI 密钥。只授予 platform_admin。
	PermOpenAPIKeysRead  = "openapi_keys:read"
	PermOpenAPIKeysWrite = "openapi_keys:write"

	// Gateway 控制面：读取应用于 trace/审计，写入用于 Key、路由与发布。
	PermGatewayRead  = "gateway:read"
	PermGatewayWrite = "gateway:write"
	// PermGatewayBodyRead 允许读取 Gateway 捕获的原始请求/响应正文
	// （request-log 与 trace content）。这些正文按原样保存，可能包含
	// Authorization 等凭证；每次读取都会写入审计。首版只授予
	// platform_admin。
	PermGatewayBodyRead = "gateway:body_read"

	// Sandbox Runtime：通用执行能力，不属于 Skill 评估专用权限。
	PermSandboxesRead      = "sandboxes:read"
	PermSandboxesManage    = "sandboxes:manage"
	PermSandboxesExec      = "sandboxes:exec"
	PermSandboxWorkersRead = "sandbox_workers:read"
)

// Built-in role names. Phase 1 binds each user to exactly one role.
const (
	RolePlatformAdmin   = "platform_admin"
	RoleSecurityAdmin   = "security_admin"
	RoleSecurityAnalyst = "security_analyst"
	RoleEndpointAdmin   = "endpoint_admin"
	RoleViewer          = "viewer"
)

// allPermissions is the canonical, ordered list of every registered permission.
// platform_admin owns all of them.
var allPermissions = []string{
	PermModelsRead, PermModelsTest, PermModelsWrite,
	PermReferencesRead,
	PermUsersRead, PermUsersWrite, PermRolesWrite,
	PermEndpointsRead, PermEndpointsEnroll, PermEndpointsUpdate, PermEndpointsRevoke, PermEndpointsDelete,
	PermAgentReleasesWrite,
	PermInstallKeysWrite,
	PermAssetsRead, PermAssetsContentRead, PermAssetsApprove,
	PermAssessmentsRun,
	PermFindingsRead, PermFindingsTriage,
	PermRuntimeRead, PermRuntimeReadSensitive, PermRuntimeTriage, PermRuntimeJudgmentRead, PermRuntimeJudgmentRun, PermDlpReveal,
	PermPoliciesRead, PermPoliciesDraft, PermPoliciesPublishObserve, PermPoliciesPublishBlock, PermPoliciesRollback,
	PermActionsIssue, PermActionsRead, PermActionsCancel, PermActionsRecover,
	PermAuditRead, PermAuditVerify, PermAuditExport,
	PermOpenAPIKeysRead, PermOpenAPIKeysWrite,
	PermGatewayRead, PermGatewayWrite, PermGatewayBodyRead,
	PermSandboxesRead, PermSandboxesManage, PermSandboxesExec, PermSandboxWorkersRead,
}

// BuiltinRoles is the canonical seed for the five immutable built-in roles.
// Authorization is resolved from the database (roles/role_permissions); this
// table is used for bootstrap, startup sync and legacy/test fallbacks.
var BuiltinRoles = map[string][]string{
	RolePlatformAdmin: allPermissions,
	RoleSecurityAdmin: {
		PermEndpointsRead,
		PermReferencesRead,
		PermAssetsRead, PermAssetsContentRead, PermAssetsApprove,
		PermAssessmentsRun,
		PermFindingsRead, PermFindingsTriage,
		PermRuntimeRead, PermRuntimeReadSensitive, PermRuntimeTriage, PermRuntimeJudgmentRead, PermRuntimeJudgmentRun,
		PermPoliciesRead, PermPoliciesDraft, PermPoliciesPublishObserve, PermPoliciesPublishBlock, PermPoliciesRollback,
		PermActionsIssue, PermActionsRead, PermActionsCancel, PermActionsRecover,
		PermAuditRead, PermAuditVerify, PermAuditExport,
		PermGatewayRead, PermGatewayWrite,
		PermSandboxesRead, PermSandboxesManage, PermSandboxesExec, PermSandboxWorkersRead,
	},
	RoleSecurityAnalyst: {
		PermEndpointsRead,
		PermAssetsRead, PermAssetsContentRead,
		PermFindingsRead, PermFindingsTriage,
		PermRuntimeRead, PermRuntimeReadSensitive, PermRuntimeTriage, PermRuntimeJudgmentRead, PermRuntimeJudgmentRun,
		PermPoliciesRead,
		PermActionsRead,
		PermAuditRead,
		PermGatewayRead,
		PermSandboxesRead, PermSandboxesExec,
	},
	RoleEndpointAdmin: {
		PermEndpointsRead, PermEndpointsEnroll, PermEndpointsUpdate, PermEndpointsRevoke, PermEndpointsDelete,
		PermAssetsRead,
		PermFindingsRead,
		PermActionsRead,
		PermAuditRead,
	},
	RoleViewer: {
		PermEndpointsRead,
		PermAssetsRead,
		PermFindingsRead,
		PermRuntimeRead,
		PermPoliciesRead,
	},
}

// RoleDisplayNames maps role codes to human-readable labels.
var RoleDisplayNames = map[string]string{
	RolePlatformAdmin:   "平台管理员",
	RoleSecurityAdmin:   "安全管理员",
	RoleSecurityAnalyst: "安全分析员",
	RoleEndpointAdmin:   "端点管理员",
	RoleViewer:          "只读查看者",
}

// RoleExists reports whether name is a built-in role.
func RoleExists(name string) bool {
	_, ok := BuiltinRoles[name]
	return ok
}

// PermissionsFor returns a copy of the permission set for a built-in role.
func PermissionsFor(role string) []string {
	perms, ok := BuiltinRoles[role]
	if !ok {
		return nil
	}
	out := make([]string, len(perms))
	copy(out, perms)
	return out
}

// HasPermission reports whether role grants perm.
func HasPermission(role, perm string) bool {
	for _, p := range BuiltinRoles[role] {
		if p == perm {
			return true
		}
	}
	return false
}

// AllPermissions returns a copy of the full permission registry.
func AllPermissions() []string {
	out := make([]string, len(allPermissions))
	copy(out, allPermissions)
	return out
}
