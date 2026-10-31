package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func scanAsset(row rowScanner) (inventory.Asset, error) {
	var a inventory.Asset
	err := row.Scan(&a.ID, &a.OrganizationID, &a.AssetType, &a.Name, &a.Observed, &a.Approved, &a.OwnerID, &a.CreatedAt, &a.UpdatedAt)
	return a, err
}

func (s *Store) ListAssets(ctx context.Context, orgID, cursor string, limit int, filter inventory.AssetFilter) ([]inventory.Asset, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id, organization_id, asset_type, name, observed, approved, owner_id, created_at, updated_at
FROM assets WHERE organization_id = $1`
	args := []any{orgID}
	if filter.AssetType != "" {
		args = append(args, string(filter.AssetType))
		q += fmt.Sprintf(` AND asset_type = $%d`, len(args))
	}
	if filter.Approved != nil {
		args = append(args, *filter.Approved)
		q += fmt.Sprintf(` AND approved = $%d`, len(args))
	}
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var assets []inventory.Asset
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, "", err
		}
		assets = append(assets, a)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(assets) > limit {
		assets = assets[:limit]
		next = assets[limit-1].ID
	}
	return assets, next, nil
}

func (s *Store) GetAsset(ctx context.Context, orgID, assetID string) (inventory.Asset, error) {
	a, err := scanAsset(s.pool.QueryRow(ctx,
		`SELECT id, organization_id, asset_type, name, observed, approved, owner_id, created_at, updated_at
FROM assets WHERE organization_id = $1 AND id = $2`, orgID, assetID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.Asset{}, inventory.ErrNotFound
	}
	return a, err
}

func (s *Store) GetAssetVersions(ctx context.Context, orgID, assetID string) ([]inventory.AssetVersion, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, asset_id, organization_id, version, content_hash, content_state, byte_size, retention_until, created_at
FROM asset_versions WHERE organization_id = $1 AND asset_id = $2 ORDER BY created_at DESC`, orgID, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.AssetVersion
	for rows.Next() {
		var v inventory.AssetVersion
		if err := rows.Scan(&v.ID, &v.AssetID, &v.OrganizationID, &v.Version, &v.ContentHash, &v.ContentState, &v.ByteSize, &v.RetentionUntil, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) GetAssetRelationships(ctx context.Context, orgID, assetID string) ([]inventory.AssetRelationship, error) {
	rows, err := s.pool.Query(ctx, `
SELECT src_asset_id, dst_asset_id, relation, version
FROM asset_relationships
WHERE (src_asset_id = $1 OR dst_asset_id = $1)
  AND src_asset_id IN (SELECT id FROM assets WHERE organization_id = $2)`, assetID, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.AssetRelationship
	for rows.Next() {
		var r inventory.AssetRelationship
		if err := rows.Scan(&r.SrcAssetID, &r.DstAssetID, &r.Relation, &r.Version); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetAssetObservations(ctx context.Context, orgID, assetID string) ([]inventory.EndpointAssetObservation, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, organization_id, endpoint_id, asset_id, asset_version_id, source_scope, source_key, source_path, permission_state, state, first_seen_at, last_seen_at
FROM endpoint_asset_observations WHERE organization_id = $1 AND asset_id = $2`, orgID, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.EndpointAssetObservation
	for rows.Next() {
		var o inventory.EndpointAssetObservation
		if err := rows.Scan(&o.ID, &o.OrganizationID, &o.EndpointID, &o.AssetID, &o.AssetVersionID, &o.SourceScope, &o.SourceKey, &o.SourcePath, &o.PermissionState, &o.State, &o.FirstSeenAt, &o.LastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) ApproveAsset(ctx context.Context, orgID, assetID string, approved bool, ownerID *string) (inventory.Asset, error) {
	tag, err := s.pool.Exec(ctx, `
UPDATE assets SET approved = $1, owner_id = COALESCE($2, owner_id), updated_at = now()
WHERE organization_id = $3 AND id = $4`, approved, ownerID, orgID, assetID)
	if err != nil {
		return inventory.Asset{}, err
	}
	if tag.RowsAffected() == 0 {
		return inventory.Asset{}, inventory.ErrNotFound
	}
	return s.GetAsset(ctx, orgID, assetID)
}

// UpsertAssetObservation idempotently records an asset, its version and an
// endpoint observation. The observation unique key is
// (endpoint_id, source_scope, source_key).
func (s *Store) UpsertAssetObservation(ctx context.Context, orgID string, asset inventory.Asset, version inventory.AssetVersion, obs inventory.EndpointAssetObservation) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var assetID string
	if asset.ID == "" {
		if err := tx.QueryRow(ctx, `
INSERT INTO assets (organization_id, asset_type, name, observed, approved, owner_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id`, orgID, string(asset.AssetType), asset.Name, asset.Observed, asset.Approved, asset.OwnerID).Scan(&assetID); err != nil {
			return err
		}
	} else {
		// 资产 ID 由内容/来源派生，不同组织可能相同；冲突时只允许同组织更新，
		// 否则视为跨租户冲突并拒绝（不得改写他组织的资产行）。
		if err := tx.QueryRow(ctx, `
INSERT INTO assets (id, organization_id, asset_type, name, observed, approved, owner_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, observed = EXCLUDED.observed, updated_at = now()
WHERE assets.organization_id = EXCLUDED.organization_id
RETURNING id`, asset.ID, orgID, string(asset.AssetType), asset.Name, asset.Observed, asset.Approved, asset.OwnerID).Scan(&assetID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return inventory.ErrNotFound
			}
			return err
		}
	}

	var versionID string
	if err := tx.QueryRow(ctx, `
INSERT INTO asset_versions (organization_id, asset_id, version, content_hash, content_state, byte_size)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (organization_id, asset_id, content_hash) DO UPDATE SET content_state = EXCLUDED.content_state, byte_size = EXCLUDED.byte_size
RETURNING id`, orgID, assetID, version.Version, version.ContentHash, version.ContentState, version.ByteSize).Scan(&versionID); err != nil {
		return err
	}

	// 内容可能先于快照上传：快照入库后把同哈希的 Skill 内容回填到资产版本。
	if _, err := tx.Exec(ctx, `
UPDATE skill_contents SET asset_version_id = $1
WHERE organization_id = $2 AND sha256 = $3 AND asset_version_id IS NULL`,
		versionID, orgID, version.ContentHash); err != nil {
		return err
	}

	_, err = tx.Exec(ctx, `
INSERT INTO endpoint_asset_observations
  (organization_id, endpoint_id, asset_id, asset_version_id, source_scope, source_key, source_path, permission_state, state, first_seen_at, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'observed', now(), now())
ON CONFLICT (endpoint_id, source_scope, source_key) DO UPDATE
  SET asset_id = EXCLUDED.asset_id, asset_version_id = EXCLUDED.asset_version_id,
      source_path = EXCLUDED.source_path, permission_state = EXCLUDED.permission_state,
      state = 'observed', last_seen_at = now()`,
		orgID, obs.EndpointID, assetID, versionID, obs.SourceScope, obs.SourceKey, obs.SourcePath, obs.PermissionState)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// TombstoneAbsentObservations marks observations of (endpoint, source_scope)
// not present in presentSourceKeys as removed.
func (s *Store) TombstoneAbsentObservations(ctx context.Context, orgID, endpointID, sourceScope string, presentSourceKeys []string) error {
	_, err := s.pool.Exec(ctx, `
UPDATE endpoint_asset_observations
SET state = 'removed'
WHERE organization_id = $1 AND endpoint_id = $2 AND source_scope = $3
  AND NOT (source_key = ANY($4::text[]))`,
		orgID, endpointID, sourceScope, presentSourceKeys)
	return err
}

func (s *Store) SkillContentExists(ctx context.Context, orgID, sha256 string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM skill_contents WHERE organization_id = $1 AND sha256 = $2)`, orgID, sha256).Scan(&exists)
	return exists, err
}

func (s *Store) StoreSkillContent(ctx context.Context, orgID string, content inventory.SkillContent) error {
	_, err := s.pool.Exec(ctx, `
INSERT INTO skill_contents (organization_id, sha256, asset_version_id, archive, manifest, byte_size, retention_until)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (organization_id, sha256) DO NOTHING`,
		orgID, content.SHA256, content.AssetVersionID, content.Archive, content.Manifest, content.ByteSize, content.RetentionUntil)
	return err
}

func (s *Store) GetSkillContent(ctx context.Context, orgID, sha256 string) (inventory.SkillContent, error) {
	var c inventory.SkillContent
	err := s.pool.QueryRow(ctx, `
SELECT id, organization_id, sha256, asset_version_id, archive, manifest, byte_size, retention_until, created_at
FROM skill_contents WHERE organization_id = $1 AND sha256 = $2`, orgID, sha256).Scan(
		&c.ID, &c.OrganizationID, &c.SHA256, &c.AssetVersionID, &c.Archive, &c.Manifest, &c.ByteSize, &c.RetentionUntil, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.SkillContent{}, inventory.ErrNotFound
	}
	return c, err
}
