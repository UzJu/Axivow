package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

func (s *Store) IsBootstrapped(ctx context.Context) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM organizations)`).Scan(&exists)
	return exists, err
}

func (s *Store) GetOrganization(ctx context.Context) (identity.Organization, error) {
	var org identity.Organization
	err := s.pool.QueryRow(ctx,
		`SELECT id, name FROM organizations ORDER BY created_at ASC LIMIT 1`).Scan(&org.ID, &org.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.Organization{}, identity.ErrNotFound
	}
	return org, err
}

// Bootstrap seeds the single organization, built-in roles and the initial
// admin in one transaction. It must only be called when IsBootstrapped is
// false; it never re-creates the default credentials.
func (s *Store) Bootstrap(ctx context.Context, org identity.Organization, roles []identity.Role, admin identity.CreateUser) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx,
		`INSERT INTO organizations (id, name) VALUES ($1, $2)`, org.ID, org.Name); err != nil {
		return err
	}

	roleIDs := make(map[string]string, len(roles))
	if len(roles) > 0 {
		codes := make([]string, 0, len(roles)*8)
		for _, role := range roles {
			codes = append(codes, role.Permissions...)
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO permissions (code)
SELECT unnest($1::text[])
ON CONFLICT (code) DO NOTHING`, codes); err != nil {
			return err
		}
	}
	for _, role := range roles {
		var roleID string
		if err := tx.QueryRow(ctx, `
INSERT INTO roles (organization_id, name, display_name, is_builtin)
VALUES ($1, $2, $3, true)
ON CONFLICT (organization_id, name)
DO UPDATE SET display_name = EXCLUDED.display_name, is_builtin = true
RETURNING id`, org.ID, role.Name, role.DisplayName).Scan(&roleID); err != nil {
			return err
		}
		roleIDs[role.Name] = roleID
		if err := replaceRolePermissions(ctx, tx, roleID, role.Permissions); err != nil {
			return err
		}
	}

	adminRoleID, ok := roleIDs[admin.Role]
	if !ok {
		return fmt.Errorf("管理员角色未在种子角色中: %s", admin.Role)
	}
	var adminID string
	if err := tx.QueryRow(ctx, `
INSERT INTO users (organization_id, username, username_normalized, display_name, password_hash, must_change_password)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id`,
		org.ID, admin.Username, normalizeUsername(admin.Username), admin.DisplayName,
		admin.PasswordHash, admin.MustChangePassword).Scan(&adminID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)`, adminID, adminRoleID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO bootstrap_state (seed_done, seeded_at) VALUES (true, now()) ON CONFLICT (id) DO UPDATE SET seed_done = true, seeded_at = now()`); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}

	// Verify the seed took effect by checking the org exists.
	if _, err := s.IsBootstrapped(ctx); err != nil {
		return err
	}
	if _, err := s.GetUserByUsername(ctx, org.ID, admin.Username); errors.Is(err, identity.ErrNotFound) {
		return fmt.Errorf("Bootstrap 后未找到管理员账号 %q", admin.Username)
	}
	return nil
}
