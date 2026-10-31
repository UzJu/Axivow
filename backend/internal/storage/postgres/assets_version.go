package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// FindAssetVersionByHash returns the newest asset version id with the given
// content hash, used to link an uploaded Skill archive to its asset version.
func (s *Store) FindAssetVersionByHash(ctx context.Context, orgID, contentHash string) (string, bool, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
SELECT id FROM asset_versions
WHERE organization_id = $1 AND content_hash = $2
ORDER BY created_at DESC LIMIT 1`, orgID, contentHash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}
