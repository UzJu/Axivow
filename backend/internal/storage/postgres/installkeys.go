package postgres

import (
	"context"
	"errors"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/jackc/pgx/v5"
)

const installKeyNeverExpires = "9999-12-31T00:00:00Z"

// GetActiveInstallKey returns the organization's current install key.
func (s *Store) GetActiveInstallKey(ctx context.Context, orgID string) (inventory.InstallKey, error) {
	return scanInstallKey(s.pool.QueryRow(ctx, `
SELECT id, organization_id, name, prefix, secret_ciphertext, created_by, created_at, last_used_at, revoked_at
FROM enrollment_tokens
WHERE organization_id = $1 AND kind = 'install' AND revoked_at IS NULL`, orgID))
}

// EnsureInstallKey returns the active key, creating one when the organization
// has none. It is safe under concurrent first reads: the partial unique index
// makes the losing insert a no-op and the existing row is read back.
func (s *Store) EnsureInstallKey(ctx context.Context, orgID, name, prefix, tokenHash, ciphertext, createdBy string) (inventory.InstallKey, error) {
	key, err := s.GetActiveInstallKey(ctx, orgID)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, inventory.ErrNotFound) {
		return inventory.InstallKey{}, err
	}
	if _, err := s.pool.Exec(ctx, `
INSERT INTO enrollment_tokens (organization_id, token_hash, os, device_group_id, expires_at, max_uses,
                               created_by, kind, name, prefix, secret_ciphertext)
VALUES ($1, $2, '', NULL, $3, 0, $4, 'install', $5, $6, $7)
ON CONFLICT DO NOTHING`,
		orgID, tokenHash, installKeyNeverExpires, createdBy, name, prefix, ciphertext); err != nil {
		return inventory.InstallKey{}, err
	}
	return s.GetActiveInstallKey(ctx, orgID)
}

// RotateInstallKey revokes the active key and creates a replacement in one
// transaction. Existing device tokens are unaffected.
func (s *Store) RotateInstallKey(ctx context.Context, orgID, name, prefix, tokenHash, ciphertext, createdBy string) (inventory.InstallKey, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return inventory.InstallKey{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
UPDATE enrollment_tokens SET revoked_at = now()
WHERE organization_id = $1 AND kind = 'install' AND revoked_at IS NULL`, orgID); err != nil {
		return inventory.InstallKey{}, err
	}
	key, err := scanInstallKey(tx.QueryRow(ctx, `
INSERT INTO enrollment_tokens (organization_id, token_hash, os, device_group_id, expires_at, max_uses,
                               created_by, kind, name, prefix, secret_ciphertext)
VALUES ($1, $2, '', NULL, $3, 0, $4, 'install', $5, $6, $7)
RETURNING id, organization_id, name, prefix, secret_ciphertext, created_by, created_at, last_used_at, revoked_at`,
		orgID, tokenHash, installKeyNeverExpires, createdBy, name, prefix, ciphertext))
	if err != nil {
		return inventory.InstallKey{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return inventory.InstallKey{}, err
	}
	return key, nil
}

// RevokeInstallKey disables installation until an administrator rotates.
func (s *Store) RevokeInstallKey(ctx context.Context, orgID string) error {
	tag, err := s.pool.Exec(ctx, `
UPDATE enrollment_tokens SET revoked_at = now()
WHERE organization_id = $1 AND kind = 'install' AND revoked_at IS NULL`, orgID)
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
	err := row.Scan(&key.ID, &key.OrganizationID, &key.Name, &key.Prefix, &key.SecretCiphertext,
		&key.CreatedBy, &key.CreatedAt, &key.LastUsedAt, &key.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.InstallKey{}, inventory.ErrNotFound
	}
	if err != nil {
		return inventory.InstallKey{}, err
	}
	return key, nil
}
