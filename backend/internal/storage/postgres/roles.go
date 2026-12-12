package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// ListRolesPage returns one offset-paged slice of the organization's roles
// plus the organization-wide total. Roles are ordered built-in first, then by
// name; permissions are joined only for the paged ids.
func (s *Store) ListRolesPage(ctx context.Context, orgID string, page, pageSize int) ([]identity.Role, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}

	var total int
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM roles WHERE organization_id = $1`, orgID).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.pool.Query(ctx, `
WITH page AS (
    SELECT r.id, r.name, r.display_name, r.is_builtin,
           (SELECT COUNT(*) FROM user_roles ur WHERE ur.role_id = r.id) AS user_count
    FROM roles r
    WHERE r.organization_id = $1
    ORDER BY r.is_builtin DESC, r.name, r.id
    LIMIT $2 OFFSET $3
)
SELECT page.id, page.name, page.display_name, page.is_builtin, page.user_count, p.code
FROM page
LEFT JOIN role_permissions rp ON rp.role_id = page.id
LEFT JOIN permissions p ON p.id = rp.permission_id
ORDER BY page.is_builtin DESC, page.name, page.id, p.code`,
		orgID, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	byID := make(map[string]*identity.Role)
	var order []string
	for rows.Next() {
		var (
			id, name, displayName string
			isBuiltin             bool
			userCount             int
			code                  *string
		)
		if err := rows.Scan(&id, &name, &displayName, &isBuiltin, &userCount, &code); err != nil {
			return nil, 0, err
		}
		role, ok := byID[id]
		if !ok {
			role = &identity.Role{
				ID:          id,
				Name:        name,
				DisplayName: displayName,
				IsBuiltin:   isBuiltin,
				UserCount:   userCount,
			}
			byID[id] = role
			order = append(order, id)
		}
		if code != nil {
			role.Permissions = append(role.Permissions, *code)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	roles := make([]identity.Role, 0, len(order))
	for _, id := range order {
		roles = append(roles, *byID[id])
	}
	return roles, total, nil
}

func (s *Store) GetRole(ctx context.Context, orgID, roleID string) (identity.Role, error) {
	var role identity.Role
	err := s.pool.QueryRow(ctx, `
SELECT r.id, r.name, r.display_name, r.is_builtin,
       (SELECT COUNT(*) FROM user_roles ur WHERE ur.role_id = r.id)
FROM roles r
WHERE r.organization_id = $1 AND r.id::text = $2`, orgID, roleID).Scan(
		&role.ID, &role.Name, &role.DisplayName, &role.IsBuiltin, &role.UserCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.Role{}, identity.ErrNotFound
	}
	if err != nil {
		return identity.Role{}, err
	}
	perms, err := s.PermissionsForRole(ctx, orgID, role.Name)
	if err != nil {
		return identity.Role{}, err
	}
	role.Permissions = perms
	return role, nil
}

func (s *Store) RoleExists(ctx context.Context, orgID, name string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM roles WHERE organization_id = $1 AND name = $2)`,
		orgID, name).Scan(&exists)
	return exists, err
}

func (s *Store) PermissionsForRole(ctx context.Context, orgID, name string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
SELECT p.code
FROM roles r
JOIN role_permissions rp ON rp.role_id = r.id
JOIN permissions p ON p.id = rp.permission_id
WHERE r.organization_id = $1 AND r.name = $2
ORDER BY p.code`, orgID, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var codes []string
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	return codes, rows.Err()
}

// replaceRolePermissions swaps the role's permission set inside tx. Unknown
// codes are rejected so a role can never reference an unregistered permission.
func replaceRolePermissions(ctx context.Context, tx pgx.Tx, roleID string, permissions []string) error {
	codes := make([]string, 0, len(permissions))
	seen := make(map[string]bool, len(permissions))
	for _, code := range permissions {
		if seen[code] {
			continue
		}
		seen[code] = true
		codes = append(codes, code)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM role_permissions WHERE role_id = $1`, roleID); err != nil {
		return err
	}
	if len(codes) == 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO role_permissions (role_id, permission_id)
SELECT $1, id FROM permissions WHERE code = ANY($2::text[])`, roleID, codes)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != int64(len(codes)) {
		return identity.ErrInvalidPermission
	}
	return nil
}

func (s *Store) CreateRole(ctx context.Context, orgID string, input identity.RoleInput) (identity.Role, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return identity.Role{}, err
	}
	defer tx.Rollback(ctx)

	var roleID string
	err = tx.QueryRow(ctx, `
INSERT INTO roles (organization_id, name, display_name, is_builtin)
VALUES ($1, $2, $3, false)
RETURNING id`, orgID, input.Name, input.DisplayName).Scan(&roleID)
	if err != nil {
		if isUniqueViolation(err) {
			return identity.Role{}, identity.ErrRoleNameTaken
		}
		return identity.Role{}, err
	}
	if err := replaceRolePermissions(ctx, tx, roleID, input.Permissions); err != nil {
		return identity.Role{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return identity.Role{}, err
	}
	return s.GetRole(ctx, orgID, roleID)
}

func (s *Store) UpdateRole(ctx context.Context, orgID, roleID string, patch identity.RolePatch) (identity.Role, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return identity.Role{}, err
	}
	defer tx.Rollback(ctx)

	var isBuiltin bool
	err = tx.QueryRow(ctx, `
SELECT is_builtin FROM roles
WHERE organization_id = $1 AND id::text = $2
FOR UPDATE`, orgID, roleID).Scan(&isBuiltin)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.Role{}, identity.ErrNotFound
	}
	if err != nil {
		return identity.Role{}, err
	}
	if isBuiltin {
		return identity.Role{}, identity.ErrBuiltinRole
	}

	if patch.DisplayName != nil {
		if _, err := tx.Exec(ctx,
			`UPDATE roles SET display_name = $1 WHERE organization_id = $2 AND id::text = $3`,
			*patch.DisplayName, orgID, roleID); err != nil {
			return identity.Role{}, err
		}
	}
	if patch.Permissions != nil {
		if err := replaceRolePermissions(ctx, tx, roleID, *patch.Permissions); err != nil {
			return identity.Role{}, err
		}
	}
	if _, err := tx.Exec(ctx,
		`UPDATE roles SET updated_at = now() WHERE organization_id = $1 AND id::text = $2`,
		orgID, roleID); err != nil {
		return identity.Role{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return identity.Role{}, err
	}
	return s.GetRole(ctx, orgID, roleID)
}

func (s *Store) DeleteRole(ctx context.Context, orgID, roleID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var isBuiltin bool
	err = tx.QueryRow(ctx, `
SELECT is_builtin FROM roles
WHERE organization_id = $1 AND id::text = $2
FOR UPDATE`, orgID, roleID).Scan(&isBuiltin)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.ErrNotFound
	}
	if err != nil {
		return err
	}
	if isBuiltin {
		return identity.ErrBuiltinRole
	}

	var userCount int
	if err := tx.QueryRow(ctx,
		`SELECT COUNT(*) FROM user_roles WHERE role_id = $1`, roleID).Scan(&userCount); err != nil {
		return err
	}
	if userCount > 0 {
		return identity.ErrRoleInUse
	}
	if _, err := tx.Exec(ctx, `DELETE FROM roles WHERE id::text = $1`, roleID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SyncBuiltinRoles makes every organization's built-in roles match the
// code-defined seed. It is idempotent and never touches custom roles.
func (s *Store) SyncBuiltinRoles(ctx context.Context, roles []identity.Role) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
INSERT INTO permissions (code)
SELECT unnest($1::text[])
ON CONFLICT (code) DO NOTHING`, identity.AllPermissions()); err != nil {
		return err
	}

	orgRows, err := tx.Query(ctx, `SELECT id FROM organizations`)
	if err != nil {
		return err
	}
	var orgIDs []string
	for orgRows.Next() {
		var id string
		if err := orgRows.Scan(&id); err != nil {
			orgRows.Close()
			return err
		}
		orgIDs = append(orgIDs, id)
	}
	orgRows.Close()
	if err := orgRows.Err(); err != nil {
		return err
	}

	for _, orgID := range orgIDs {
		for _, role := range roles {
			var roleID string
			err := tx.QueryRow(ctx, `
INSERT INTO roles (organization_id, name, display_name, is_builtin)
VALUES ($1, $2, $3, true)
ON CONFLICT (organization_id, name)
DO UPDATE SET display_name = EXCLUDED.display_name, is_builtin = true, updated_at = now()
RETURNING id`, orgID, role.Name, role.DisplayName).Scan(&roleID)
			if err != nil {
				return fmt.Errorf("同步内置角色 %s: %w", role.Name, err)
			}
			if err := replaceRolePermissions(ctx, tx, roleID, role.Permissions); err != nil {
				return fmt.Errorf("同步内置角色权限 %s: %w", role.Name, err)
			}
		}
	}
	return tx.Commit(ctx)
}
