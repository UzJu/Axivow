package postgres

import (
	"context"
	"errors"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/jackc/pgx/v5"
)

const installKeyNeverExpires = "9999-12-31T00:00:00Z"

// installKeySelectColumns 必须与 scanInstallKey 的扫描顺序一致。
const installKeySelectColumns = `id, organization_id, device_group_id, name, prefix,
       secret_ciphertext, created_by, created_at, last_used_at, revoked_at`

// GetActiveInstallKey returns the active install key for the organization or,
// when departmentID is non-nil, for that department only.
func (s *Store) GetActiveInstallKey(ctx context.Context, orgID string, departmentID *string) (inventory.InstallKey, error) {
	return scanInstallKey(s.pool.QueryRow(ctx, `
SELECT `+installKeySelectColumns+`
FROM enrollment_tokens
WHERE organization_id = $1 AND kind = 'install' AND revoked_at IS NULL
  AND device_group_id IS NOT DISTINCT FROM $2::uuid`, orgID, departmentID))
}

// EnsureInstallKey returns the active key for the scope, creating one when the
// scope has none. It is safe under concurrent first reads: the partial unique
// index makes the losing insert a no-op and the existing row is read back.
func (s *Store) EnsureInstallKey(ctx context.Context, orgID string, departmentID *string, name, prefix, tokenHash, ciphertext, createdBy string) (inventory.InstallKey, error) {
	key, err := s.GetActiveInstallKey(ctx, orgID, departmentID)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, inventory.ErrNotFound) {
		return inventory.InstallKey{}, err
	}
	if _, err := s.pool.Exec(ctx, `
INSERT INTO enrollment_tokens (organization_id, token_hash, os, device_group_id, expires_at, max_uses,
                               created_by, kind, name, prefix, secret_ciphertext)
VALUES ($1, $2, '', $3::uuid, $4, 0, $5, 'install', $6, $7, $8)
ON CONFLICT DO NOTHING`,
		orgID, tokenHash, departmentID, installKeyNeverExpires, createdBy, name, prefix, ciphertext); err != nil {
		return inventory.InstallKey{}, err
	}
	return s.GetActiveInstallKey(ctx, orgID, departmentID)
}

// RotateInstallKey revokes the active key for the scope and creates a
// replacement in one transaction. Existing device tokens are unaffected.
func (s *Store) RotateInstallKey(ctx context.Context, orgID string, departmentID *string, name, prefix, tokenHash, ciphertext, createdBy string) (inventory.InstallKey, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return inventory.InstallKey{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
UPDATE enrollment_tokens SET revoked_at = now()
WHERE organization_id = $1 AND kind = 'install' AND revoked_at IS NULL
  AND device_group_id IS NOT DISTINCT FROM $2::uuid`, orgID, departmentID); err != nil {
		return inventory.InstallKey{}, err
	}
	key, err := scanInstallKey(tx.QueryRow(ctx, `
INSERT INTO enrollment_tokens (organization_id, token_hash, os, device_group_id, expires_at, max_uses,
                               created_by, kind, name, prefix, secret_ciphertext)
VALUES ($1, $2, '', $3::uuid, $4, 0, $5, 'install', $6, $7, $8)
RETURNING `+installKeySelectColumns,
		orgID, tokenHash, departmentID, installKeyNeverExpires, createdBy, name, prefix, ciphertext))
	if err != nil {
		return inventory.InstallKey{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return inventory.InstallKey{}, err
	}
	return key, nil
}

// RevokeInstallKey disables installation for the scope until an administrator
// rotates a replacement.
func (s *Store) RevokeInstallKey(ctx context.Context, orgID string, departmentID *string) error {
	tag, err := s.pool.Exec(ctx, `
UPDATE enrollment_tokens SET revoked_at = now()
WHERE organization_id = $1 AND kind = 'install' AND revoked_at IS NULL
  AND device_group_id IS NOT DISTINCT FROM $2::uuid`, orgID, departmentID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return inventory.ErrNotFound
	}
	return nil
}

func scanInstallKey(row pgx.Row) (inventory.InstallKey, error) {
	var key inventory.InstallKey
	err := row.Scan(&key.ID, &key.OrganizationID, &key.DepartmentID, &key.Name, &key.Prefix,
		&key.SecretCiphertext, &key.CreatedBy, &key.CreatedAt, &key.LastUsedAt, &key.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.InstallKey{}, inventory.ErrNotFound
	}
	if err != nil {
		return inventory.InstallKey{}, err
	}
	return key, nil
}
