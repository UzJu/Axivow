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

func TestGatewayBodyReadPermission(t *testing.T) {
	registered := false
	for _, p := range AllPermissions() {
		if p == PermGatewayBodyRead {
			registered = true
		}
	}
	if !registered {
		t.Fatalf("%s 未注册到 allPermissions", PermGatewayBodyRead)
	}
	if !HasPermission(RolePlatformAdmin, PermGatewayBodyRead) {
		t.Fatalf("%s 应允许 %s", RolePlatformAdmin, PermGatewayBodyRead)
	}
	for _, role := range []string{RoleSecurityAdmin, RoleSecurityAnalyst, RoleEndpointAdmin, RoleViewer} {
		if HasPermission(role, PermGatewayBodyRead) {
			t.Errorf("角色 %s 不应默认允许 %s", role, PermGatewayBodyRead)
		}
	}
	// The metadata permission stays granted to non-platform roles that had it.
	for _, role := range []string{RoleSecurityAdmin, RoleSecurityAnalyst} {
		if !HasPermission(role, PermGatewayRead) {
			t.Errorf("角色 %s 应保留 %s", role, PermGatewayRead)
		}
	}
}

func TestRBACActionApprovalAuditPermissions(t *testing.T) {
	allNew := []string{
		PermActionsRead, PermActionsCancel, PermApprovalsRead, PermApprovalsGrant,
		PermApprovalsRevoke, PermAuditVerify, PermAuditExport,
	}
	cases := []struct {
		role    string
		allowed []string
		denied  []string
	}{
		{
			role:    RolePlatformAdmin,
			allowed: allNew,
		},
		{
			role: RoleSecurityAdmin,
			allowed: []string{
				PermActionsIssue, PermActionsRead, PermActionsCancel, PermActionsRecover,
				PermApprovalsRead, PermApprovalsGrant, PermApprovalsRevoke,
				PermAuditRead, PermAuditVerify, PermAuditExport,
			},
		},
		{
			role:    RoleSecurityAnalyst,
			allowed: []string{PermActionsRead, PermApprovalsRead, PermAuditRead},
			denied: []string{
				PermActionsIssue, PermActionsCancel, PermActionsRecover,
				PermApprovalsGrant, PermApprovalsRevoke, PermAuditVerify, PermAuditExport,
			},
		},
		{
			role:    RoleEndpointAdmin,
			allowed: []string{PermActionsRead, PermAuditRead},
			denied: []string{
				PermActionsCancel, PermActionsRecover, PermApprovalsRead,
				PermApprovalsGrant, PermApprovalsRevoke, PermAuditVerify, PermAuditExport,
			},
		},
		{
			role:   RoleViewer,
			denied: []string{PermActionsRead, PermApprovalsRead, PermAuditVerify, PermAuditExport},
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
}

func TestReferencesReadPermission(t *testing.T) {
	registered := false
	for _, p := range AllPermissions() {
		if p == PermReferencesRead {
			registered = true
		}
	}
	if !registered {
		t.Fatalf("%s 未注册到 allPermissions", PermReferencesRead)
	}
	// 能编辑研判、委派、授权和审计保留的角色需要引用目录来渲染选择器。
	for _, role := range []string{RolePlatformAdmin, RoleSecurityAdmin} {
		if !HasPermission(role, PermReferencesRead) {
			t.Errorf("角色 %s 应允许 %s", role, PermReferencesRead)
		}
	}
	// 目录读取不随只读角色扩散；它们不需要创建引用。
	for _, role := range []string{RoleSecurityAnalyst, RoleEndpointAdmin, RoleViewer} {
		if HasPermission(role, PermReferencesRead) {
			t.Errorf("角色 %s 不应默认允许 %s", role, PermReferencesRead)
		}
	}
}
