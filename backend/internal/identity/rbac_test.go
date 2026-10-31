package identity

import "testing"

func TestRBACMatrix(t *testing.T) {
	// Explicit allow/deny outcomes per role, per the phase-1 matrix.
	cases := []struct {
		role    string
		allowed []string
		denied  []string
	}{
		{
			role:    RolePlatformAdmin,
			allowed: []string{PermUsersRead, PermUsersWrite, PermEndpointsRevoke, PermPoliciesPublishBlock, PermActionsIssue, PermAuditRead},
		},
		{
			role:    RoleSecurityAdmin,
			allowed: []string{PermAssetsContentRead, PermAssessmentsRun, PermPoliciesPublishBlock, PermActionsRecover},
			denied:  []string{PermUsersRead, PermUsersWrite, PermEndpointsEnroll, PermEndpointsRevoke},
		},
		{
			role:    RoleSecurityAnalyst,
			allowed: []string{PermEndpointsRead, PermAssetsContentRead, PermFindingsTriage, PermRuntimeReadSensitive},
			denied:  []string{PermAssessmentsRun, PermPoliciesPublishObserve, PermActionsIssue, PermUsersWrite},
		},
		{
			role:    RoleEndpointAdmin,
			allowed: []string{PermEndpointsRead, PermEndpointsEnroll, PermEndpointsRevoke, PermAssetsRead, PermAuditRead},
			denied:  []string{PermAssetsContentRead, PermRuntimeReadSensitive, PermAssessmentsRun, PermPoliciesDraft, PermUsersWrite},
		},
		{
			role:    RoleViewer,
			allowed: []string{PermEndpointsRead, PermAssetsRead, PermFindingsRead, PermRuntimeRead, PermPoliciesRead},
			denied:  []string{PermAssetsContentRead, PermRuntimeReadSensitive, PermPoliciesDraft, PermActionsIssue, PermUsersWrite, PermEndpointsEnroll},
		},
	}

	for _, c := range cases {
		t.Run(c.role, func(t *testing.T) {
			for _, perm := range c.allowed {
				if !HasPermission(c.role, perm) {
					t.Errorf("角色 %s 应允许 %s", c.role, perm)
				}
			}
			for _, perm := range c.denied {
				if HasPermission(c.role, perm) {
					t.Errorf("角色 %s 不应允许 %s", c.role, perm)
				}
			}
		})
	}

	// platform_admin owns the full registry.
	perms := PermissionsFor(RolePlatformAdmin)
	if len(perms) != len(AllPermissions()) {
		t.Fatalf("platform_admin 应拥有全部 %d 项权限，实际 %d", len(AllPermissions()), len(perms))
	}
}
