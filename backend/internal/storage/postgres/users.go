package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// userSelect joins a user with its single bound role. Every consumer of this
// fragment must constrain by organization_id.
const userSelect = `
SELECT u.id, u.organization_id, u.username, u.display_name, u.password_hash,
       u.must_change_password, (u.disabled_at IS NOT NULL),
       u.last_login_at, u.created_at, r.name
FROM users u
JOIN user_roles ur ON ur.user_id = u.id
JOIN roles r ON r.id = ur.role_id`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(row rowScanner) (identity.User, error) {
	var u identity.User
	err := row.Scan(
		&u.ID, &u.OrganizationID, &u.Username, &u.DisplayName, &u.PasswordHash,
		&u.MustChangePassword, &u.Disabled, &u.LastLoginAt, &u.CreatedAt, &u.Role,
	)
	return u, err
}

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Store) GetUserByUsername(ctx context.Context, orgID, username string) (identity.User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx,
		userSelect+` WHERE u.organization_id = $1 AND u.username_normalized = $2`,
		orgID, normalizeUsername(username)))
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.User{}, identity.ErrNotFound
	}
	return u, err
}

func (s *Store) GetUser(ctx context.Context, orgID, userID string) (identity.User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx,
		userSelect+` WHERE u.organization_id = $1 AND u.id = $2`,
		orgID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.User{}, identity.ErrNotFound
	}
	return u, err
}

func (s *Store) ListUsers(ctx context.Context, orgID, cursor string, limit int) ([]identity.User, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := userSelect + ` WHERE u.organization_id = $1`
	args := []any{orgID}
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND u.id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY u.id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var users []identity.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, "", err
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(users) > limit {
		users = users[:limit]
		next = users[limit-1].ID
	}
	return users, next, nil
}

// escapeLikePattern neutralizes LIKE wildcards in user-supplied search input.
func escapeLikePattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (s *Store) ListUsersPage(ctx context.Context, orgID string, filter identity.UserListFilter, page, pageSize int) ([]identity.User, int, identity.UserListSummary, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}

	where := []string{"u.organization_id = $1"}
	args := []any{orgID}
	if query := strings.TrimSpace(filter.Query); query != "" {
		args = append(args, "%"+escapeLikePattern(strings.ToLower(query))+"%")
		where = append(where, fmt.Sprintf(
			"(LOWER(u.username) LIKE $%d OR LOWER(u.display_name) LIKE $%d)", len(args), len(args)))
	}
	if filter.Role != "" {
		args = append(args, filter.Role)
		where = append(where, fmt.Sprintf("r.name = $%d", len(args)))
	}
	switch filter.Status {
	case "active":
		where = append(where, "u.disabled_at IS NULL")
	case "disabled":
		where = append(where, "u.disabled_at IS NOT NULL")
	}
	cond := strings.Join(where, " AND ")

	var total int
	if err := s.pool.QueryRow(ctx, `
SELECT COUNT(*)
FROM users u
JOIN user_roles ur ON ur.user_id = u.id
JOIN roles r ON r.id = ur.role_id
WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, identity.UserListSummary{}, err
	}

	var summary identity.UserListSummary
	if err := s.pool.QueryRow(ctx, `
SELECT COUNT(*), COUNT(*) FILTER (WHERE disabled_at IS NULL),
       COUNT(*) FILTER (WHERE must_change_password)
FROM users WHERE organization_id = $1`, orgID).Scan(
		&summary.Total, &summary.Enabled, &summary.PendingPassword); err != nil {
		return nil, 0, identity.UserListSummary{}, err
	}

	pageArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	q := userSelect + ` WHERE ` + cond + fmt.Sprintf(
		` ORDER BY u.id ASC LIMIT $%d OFFSET $%d`, len(pageArgs)-1, len(pageArgs))

	rows, err := s.pool.Query(ctx, q, pageArgs...)
	if err != nil {
		return nil, 0, identity.UserListSummary{}, err
	}
	defer rows.Close()

	var users []identity.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, identity.UserListSummary{}, err
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, identity.UserListSummary{}, err
	}
	return users, total, summary, nil
}

func (s *Store) CreateUser(ctx context.Context, orgID string, input identity.CreateUser) (identity.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return identity.User{}, err
	}
	defer tx.Rollback(ctx)

	var userID string
	err = tx.QueryRow(ctx, `
INSERT INTO users (organization_id, username, username_normalized, display_name, password_hash, must_change_password)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id`,
		orgID, input.Username, normalizeUsername(input.Username), input.DisplayName,
		input.PasswordHash, input.MustChangePassword,
	).Scan(&userID)
	if err != nil {
		if isUniqueViolation(err) {
			return identity.User{}, identity.ErrUsernameTaken
		}
		return identity.User{}, err
	}

	var roleID string
	if err := tx.QueryRow(ctx, `SELECT id FROM roles WHERE organization_id = $1 AND name = $2`, orgID, input.Role).Scan(&roleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return identity.User{}, fmt.Errorf("角色不存在: %s", input.Role)
		}
		return identity.User{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)`, userID, roleID); err != nil {
		return identity.User{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return identity.User{}, err
	}
	return s.GetUser(ctx, orgID, userID)
}

func (s *Store) UpdateUser(ctx context.Context, orgID, userID string, patch identity.UserPatch) (identity.User, error) {
	if _, err := s.GetUser(ctx, orgID, userID); err != nil {
		return identity.User{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return identity.User{}, err
	}
	defer tx.Rollback(ctx)

	if patch.DisplayName != nil {
		if _, err := tx.Exec(ctx,
			`UPDATE users SET display_name = $1 WHERE id = $2 AND organization_id = $3`,
			*patch.DisplayName, userID, orgID); err != nil {
			return identity.User{}, err
		}
	}
	if patch.Disabled != nil {
		if _, err := tx.Exec(ctx,
			`UPDATE users SET disabled_at = CASE WHEN $1 THEN now() ELSE NULL END WHERE id = $2 AND organization_id = $3`,
			*patch.Disabled, userID, orgID); err != nil {
			return identity.User{}, err
		}
	}
	if patch.Role != nil {
		var roleID string
		if err := tx.QueryRow(ctx, `SELECT id FROM roles WHERE organization_id = $1 AND name = $2`, orgID, *patch.Role).Scan(&roleID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return identity.User{}, fmt.Errorf("角色不存在: %s", *patch.Role)
			}
			return identity.User{}, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_roles WHERE user_id = $1`, userID); err != nil {
			return identity.User{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)`, userID, roleID); err != nil {
			return identity.User{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return identity.User{}, err
	}
	return s.GetUser(ctx, orgID, userID)
}

func (s *Store) SetPassword(ctx context.Context, orgID, userID, passwordHash string, mustChange bool) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE users SET password_hash = $1, must_change_password = $2 WHERE id = $3 AND organization_id = $4`,
		passwordHash, mustChange, userID, orgID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return identity.ErrNotFound
	}
	return nil
}

// ResetPasswordByUsername sets a new password hash for an account identified by
// username, used by the offline administrator recovery command.
func (s *Store) ResetPasswordByUsername(ctx context.Context, orgID, username, passwordHash string, mustChange bool) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
UPDATE users SET password_hash = $1, must_change_password = $2, disabled_at = NULL
WHERE organization_id = $3 AND username_normalized = $4
RETURNING id`, passwordHash, mustChange, orgID, normalizeUsername(username)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", identity.ErrNotFound
	}
	return id, err
}

func (s *Store) CountEnabledUsersWithRole(ctx context.Context, orgID, role string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
SELECT COUNT(*)
FROM users u
JOIN user_roles ur ON ur.user_id = u.id
JOIN roles r ON r.id = ur.role_id
WHERE u.organization_id = $1 AND r.name = $2 AND u.disabled_at IS NULL`, orgID, role).Scan(&n)
	return n, err
}
