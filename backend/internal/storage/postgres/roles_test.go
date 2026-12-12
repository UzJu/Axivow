package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

func TestRoleCRUDAndGuards(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	orgID := "00000000-0000-4000-8000-000000000101"
	bootstrapOrg(ctx, t, store, orgID, "roles-org", "admin")

	roles, total, err := store.ListRolesPage(ctx, orgID, 1, 200)
	if err != nil {
		t.Fatalf("ListRolesPage: %v", err)
	}
	if total != len(identity.BuiltinRoles) {
		t.Fatalf("角色总数 = %d，期望 %d", total, len(identity.BuiltinRoles))
	}
	if len(roles) != len(identity.BuiltinRoles) {
		t.Fatalf("内置角色数量 = %d，期望 %d", len(roles), len(identity.BuiltinRoles))
	}
	var platformAdmin identity.Role
	for _, role := range roles {
		if !role.IsBuiltin {
			t.Fatalf("角色 %s 未标记为内置", role.Name)
		}
		if role.Name == identity.RolePlatformAdmin {
			platformAdmin = role
		}
	}
	if platformAdmin.ID == "" {
		t.Fatal("缺少 platform_admin")
	}
	if platformAdmin.UserCount != 1 {
		t.Fatalf("platform_admin user_count = %d，期望 1", platformAdmin.UserCount)
	}
	if !containsCode(platformAdmin.Permissions, identity.PermRolesWrite) {
		t.Fatal("platform_admin 缺少 roles:write")
	}

	custom, err := store.CreateRole(ctx, orgID, identity.RoleInput{
		Name:        "audit_reader",
		DisplayName: "审计只读",
		Permissions: []string{identity.PermAuditRead, identity.PermAuditRead},
	})
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	if custom.ID == "" || custom.IsBuiltin {
		t.Fatalf("自定义角色字段错误: %+v", custom)
	}
	if len(custom.Permissions) != 1 || custom.Permissions[0] != identity.PermAuditRead {
		t.Fatalf("权限去重失败: %v", custom.Permissions)
	}

	if _, err := store.CreateRole(ctx, orgID, identity.RoleInput{
		Name: "audit_reader", DisplayName: "重复", Permissions: []string{identity.PermAuditRead},
	}); !errors.Is(err, identity.ErrRoleNameTaken) {
		t.Fatalf("重复角色名 err = %v，期望 ErrRoleNameTaken", err)
	}
	if _, err := store.CreateRole(ctx, orgID, identity.RoleInput{
		Name: "bad_perm", DisplayName: "坏权限", Permissions: []string{"no:such"},
	}); !errors.Is(err, identity.ErrInvalidPermission) {
		t.Fatalf("未知权限 err = %v，期望 ErrInvalidPermission", err)
	}

	exists, err := store.RoleExists(ctx, orgID, "audit_reader")
	if err != nil || !exists {
		t.Fatalf("RoleExists = %v, %v", exists, err)
	}
	perms, err := store.PermissionsForRole(ctx, orgID, "audit_reader")
	if err != nil || len(perms) != 1 {
		t.Fatalf("PermissionsForRole = %v, %v", perms, err)
	}

	display := "审计员"
	newPerms := []string{identity.PermAuditRead, identity.PermAuditExport}
	updated, err := store.UpdateRole(ctx, orgID, custom.ID, identity.RolePatch{
		DisplayName: &display,
		Permissions: &newPerms,
	})
	if err != nil {
		t.Fatalf("UpdateRole: %v", err)
	}
	if updated.DisplayName != display || len(updated.Permissions) != 2 {
		t.Fatalf("更新结果错误: %+v", updated)
	}

	if _, err := store.UpdateRole(ctx, orgID, platformAdmin.ID, identity.RolePatch{DisplayName: &display}); !errors.Is(err, identity.ErrBuiltinRole) {
		t.Fatalf("修改内置角色 err = %v，期望 ErrBuiltinRole", err)
	}
	if err := store.DeleteRole(ctx, orgID, platformAdmin.ID); !errors.Is(err, identity.ErrBuiltinRole) {
		t.Fatalf("删除内置角色 err = %v，期望 ErrBuiltinRole", err)
	}

	// 角色被用户占用时不能删除。
	hash, err := identity.HashPassword("123456")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	user, err := store.CreateUser(ctx, orgID, identity.CreateUser{
		Username: "auditor", DisplayName: "审计员", Role: "audit_reader",
		PasswordHash: hash, MustChangePassword: true,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if user.Role != "audit_reader" {
		t.Fatalf("用户角色 = %s", user.Role)
	}
	if err := store.DeleteRole(ctx, orgID, custom.ID); !errors.Is(err, identity.ErrRoleInUse) {
		t.Fatalf("删除占用角色 err = %v，期望 ErrRoleInUse", err)
	}

	if _, err := store.UpdateUser(ctx, orgID, user.ID, identity.UserPatch{Role: ptrString(identity.RoleViewer)}); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	if err := store.DeleteRole(ctx, orgID, custom.ID); err != nil {
		t.Fatalf("释放后删除角色: %v", err)
	}
	if _, err := store.GetRole(ctx, orgID, custom.ID); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("删除后 GetRole err = %v", err)
	}
}

func TestRoleOrganizationScopeAndSync(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	orgA := "00000000-0000-4000-8000-000000000102"
	bootstrapOrg(ctx, t, store, orgA, "roles-a", "admin-a")

	var orgB string
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO organizations (id, name) VALUES (gen_random_uuid(), 'roles-b') RETURNING id`).Scan(&orgB); err != nil {
		t.Fatalf("插入 org-b: %v", err)
	}

	custom, err := store.CreateRole(ctx, orgA, identity.RoleInput{
		Name: "org_a_only", DisplayName: "A 专属", Permissions: []string{identity.PermAuditRead},
	})
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	if _, err := store.GetRole(ctx, orgB, custom.ID); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("跨组织 GetRole err = %v，期望 ErrNotFound", err)
	}
	if ok, err := store.RoleExists(ctx, orgB, "org_a_only"); err != nil || ok {
		t.Fatalf("跨组织 RoleExists = %v, %v", ok, err)
	}

	// 同步内置角色应为每个组织补齐内置角色，且不触碰自定义角色。
	if err := store.SyncBuiltinRoles(ctx, seedBuiltinRoles()); err != nil {
		t.Fatalf("SyncBuiltinRoles: %v", err)
	}
	rolesB, totalB, err := store.ListRolesPage(ctx, orgB, 1, 200)
	if err != nil {
		t.Fatalf("ListRolesPage(org-b): %v", err)
	}
	if totalB != len(identity.BuiltinRoles) || len(rolesB) != len(identity.BuiltinRoles) {
		t.Fatalf("org-b 内置角色数量 = %d / %d", len(rolesB), totalB)
	}
	rolesA, totalA, err := store.ListRolesPage(ctx, orgA, 1, 200)
	if err != nil {
		t.Fatalf("ListRolesPage(org-a): %v", err)
	}
	if totalA != len(identity.BuiltinRoles)+1 || len(rolesA) != len(identity.BuiltinRoles)+1 {
		t.Fatalf("org-a 角色数量 = %d / %d", len(rolesA), totalA)
	}
	found := false
	for _, role := range rolesA {
		if role.ID == custom.ID {
			found = true
			if role.IsBuiltin {
				t.Fatal("自定义角色被标记为内置")
			}
		}
	}
	if !found {
		t.Fatal("同步后自定义角色丢失")
	}
}

func containsCode(codes []string, want string) bool {
	for _, code := range codes {
		if code == want {
			return true
		}
	}
	return false
}

func ptrString(s string) *string { return &s }
