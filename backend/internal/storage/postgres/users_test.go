package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

func seedBuiltinRoles() []identity.Role {
	roles := make([]identity.Role, 0, len(identity.BuiltinRoles))
	for name, perms := range identity.BuiltinRoles {
		roles = append(roles, identity.Role{Name: name, DisplayName: identity.RoleDisplayNames[name], Permissions: perms})
	}
	return roles
}

func bootstrapOrg(ctx context.Context, t *testing.T, store *Store, orgID, orgName, adminUsername string) {
	t.Helper()
	hash, err := identity.HashPassword("123456")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	err = store.Bootstrap(ctx, identity.Organization{ID: orgID, Name: orgName}, seedBuiltinRoles(), identity.CreateUser{
		Username:           adminUsername,
		DisplayName:        "管理员",
		Role:               identity.RolePlatformAdmin,
		PasswordHash:       hash,
		MustChangePassword: true,
	})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
}

func TestRBACAndOrganizationScope(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	orgAID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgAID, "org-a", "admin")

	// Create a second organization with its own admin user, same username.
	var orgBID string
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO organizations (id, name) VALUES (gen_random_uuid(), 'org-b') RETURNING id`).Scan(&orgBID); err != nil {
		t.Fatalf("插入 org-b: %v", err)
	}
	var roleID string
	if err := store.pool.QueryRow(ctx, `SELECT id FROM roles WHERE name = $1`, identity.RolePlatformAdmin).Scan(&roleID); err != nil {
		t.Fatalf("查询角色: %v", err)
	}
	var userBID string
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO users (organization_id, username, username_normalized, password_hash, must_change_password)
		 VALUES ($1, 'admin', 'admin', 'x', true) RETURNING id`, orgBID).Scan(&userBID); err != nil {
		t.Fatalf("插入 org-b 用户: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)`, userBID, roleID); err != nil {
		t.Fatalf("绑定 org-b 用户角色: %v", err)
	}

	adminA, err := store.GetUserByUsername(ctx, orgAID, "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername(org-a): %v", err)
	}
	adminB, err := store.GetUserByUsername(ctx, orgBID, "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername(org-b): %v", err)
	}
	if adminA.ID == adminB.ID {
		t.Fatal("两个组织的同名用户共享了同一 ID")
	}
	if adminA.OrganizationID == adminB.OrganizationID {
		t.Fatal("两个组织的用户属于同一组织")
	}

	// org A must not be able to read org B's user by ID.
	if _, err := store.GetUser(ctx, orgAID, userBID); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("org A 越权读到 org B 用户，err=%v", err)
	}

	// org A's user list must not include org B's user.
	usersA, _, err := store.ListUsers(ctx, orgAID, "", 100)
	if err != nil {
		t.Fatalf("ListUsers(org-a): %v", err)
	}
	for _, u := range usersA {
		if u.ID == userBID {
			t.Fatal("org A 的用户列表包含了 org B 的用户")
		}
	}
}
