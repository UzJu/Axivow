package identity

// Permission codes are the only authorization primitive used by HTTP routes
// and use cases. They are server-enforced and scoped to the deployment
// Organization; the frontend never performs authorization.
const (
	PermUsersRead  = "users:read"
	PermUsersWrite = "users:write"

	PermEndpointsRead   = "endpoints:read"
	PermEndpointsEnroll = "endpoints:enroll"
	PermEndpointsUpdate = "endpoints:update"
	PermEndpointsRevoke = "endpoints:revoke"

	PermAssetsRead        = "assets:read"
	PermAssetsContentRead = "assets:content_read"
	PermAssetsApprove     = "assets:approve"

	PermAssessmentsRun = "assessments:run"

	PermFindingsRead   = "findings:read"
	PermFindingsTriage = "findings:triage"

	PermRuntimeRead          = "runtime:read"
	PermRuntimeReadSensitive = "runtime:read_sensitive"

	PermPoliciesRead           = "policies:read"
	PermPoliciesDraft          = "policies:draft"
	PermPoliciesPublishObserve = "policies:publish_observe"
	PermPoliciesPublishBlock   = "policies:publish_block"
	PermPoliciesRollback       = "policies:rollback"

	PermActionsIssue   = "actions:issue"
	PermActionsRecover = "actions:recover"

	PermAuditRead = "audit:read"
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
	PermUsersRead, PermUsersWrite,
	PermEndpointsRead, PermEndpointsEnroll, PermEndpointsUpdate, PermEndpointsRevoke,
	PermAssetsRead, PermAssetsContentRead, PermAssetsApprove,
	PermAssessmentsRun,
	PermFindingsRead, PermFindingsTriage,
	PermRuntimeRead, PermRuntimeReadSensitive,
	PermPoliciesRead, PermPoliciesDraft, PermPoliciesPublishObserve, PermPoliciesPublishBlock, PermPoliciesRollback,
	PermActionsIssue, PermActionsRecover,
	PermAuditRead,
}

// BuiltinRoles maps each role name to its permission set. Absence of a
// permission is an implicit deny; there is no custom-role composition in
// phase 1.
var BuiltinRoles = map[string][]string{
	RolePlatformAdmin: allPermissions,
	RoleSecurityAdmin: {
		PermEndpointsRead,
		PermAssetsRead, PermAssetsContentRead, PermAssetsApprove,
		PermAssessmentsRun,
		PermFindingsRead, PermFindingsTriage,
		PermRuntimeRead, PermRuntimeReadSensitive,
		PermPoliciesRead, PermPoliciesDraft, PermPoliciesPublishObserve, PermPoliciesPublishBlock, PermPoliciesRollback,
		PermActionsIssue, PermActionsRecover,
		PermAuditRead,
	},
	RoleSecurityAnalyst: {
		PermEndpointsRead,
		PermAssetsRead, PermAssetsContentRead,
		PermFindingsRead, PermFindingsTriage,
		PermRuntimeRead, PermRuntimeReadSensitive,
		PermPoliciesRead,
		PermAuditRead,
	},
	RoleEndpointAdmin: {
		PermEndpointsRead, PermEndpointsEnroll, PermEndpointsUpdate, PermEndpointsRevoke,
		PermAssetsRead,
		PermFindingsRead,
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
