package postgres

import (
	"context"

	"encoding/json"
	"errors"
	"fmt"
	"github.com/UzJu/Axivow/internal/inventorywire"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func scanAsset(row rowScanner) (inventory.Asset, error) {
	var a inventory.Asset
	err := row.Scan(&a.ID, &a.OrganizationID, &a.AssetType, &a.Name, &a.AgentProduct, &a.Observed, &a.Approved, &a.OwnerID, &a.CreatedAt, &a.UpdatedAt)
	return a, err
}

// assetFilterConditions appends the filters shared by ListAssets and
// CountAssets. Query matches the asset name and the AI product reported either
// on the asset row or on any of its observations, so moving search to the
// server keeps the console's "search by name or product" behavior.
func assetFilterConditions(q string, args *[]any, filter inventory.AssetFilter) string {
	if filter.Query != "" {
		*args = append(*args, "%"+filter.Query+"%")
		pattern := len(*args)
		q += fmt.Sprintf(` AND (a.name ILIKE $%d OR a.agent_product ILIKE $%d OR EXISTS (
			SELECT 1 FROM endpoint_asset_observations o
			WHERE o.organization_id = a.organization_id AND o.asset_id = a.id AND o.agent_product ILIKE $%d))`, pattern, pattern, pattern)
	}
	if filter.AssetType != "" {
		*args = append(*args, string(filter.AssetType))
		q += fmt.Sprintf(` AND a.asset_type = $%d`, len(*args))
	}
	if filter.Approved != nil {
		*args = append(*args, *filter.Approved)
		q += fmt.Sprintf(` AND a.approved = $%d`, len(*args))
	}
	// Product and endpoint are properties of observations, not of the
	// organization-level asset row; require at least one matching observation.
	if filter.AgentProduct != "" || filter.EndpointID != "" {
		q += ` AND EXISTS (SELECT 1 FROM endpoint_asset_observations o
			WHERE o.organization_id = a.organization_id AND o.asset_id = a.id`
		if filter.EndpointID != "" {
			*args = append(*args, filter.EndpointID)
			q += fmt.Sprintf(` AND o.endpoint_id = $%d`, len(*args))
		}
		if filter.AgentProduct != "" {
			*args = append(*args, filter.AgentProduct)
			q += fmt.Sprintf(` AND o.agent_product = $%d`, len(*args))
		}
		q += `)`
	}
	return q
}

func (s *Store) ListAssets(ctx context.Context, orgID, cursor string, limit int, filter inventory.AssetFilter) ([]inventory.Asset, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT a.id, a.organization_id, a.asset_type, a.name, a.agent_product, a.observed, a.approved, a.owner_id, a.created_at, a.updated_at
FROM assets a WHERE a.organization_id = $1`
	args := []any{orgID}
	q = assetFilterConditions(q, &args, filter)
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND a.id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY a.id ASC LIMIT $%d`, len(args))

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

// CountAssets counts the assets ListAssets would page through with the same
// filters. The cursor is irrelevant for a total and is not accepted.
func (s *Store) CountAssets(ctx context.Context, orgID string, filter inventory.AssetFilter) (int, error) {
	q := `SELECT COUNT(*) FROM assets a WHERE a.organization_id = $1`
	args := []any{orgID}
	q = assetFilterConditions(q, &args, filter)
	var total int
	if err := s.pool.QueryRow(ctx, q, args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

func (s *Store) GetAsset(ctx context.Context, orgID, assetID string) (inventory.Asset, error) {
	a, err := scanAsset(s.pool.QueryRow(ctx,
		`SELECT id, organization_id, asset_type, name, agent_product, observed, approved, owner_id, created_at, updated_at
FROM assets WHERE organization_id = $1 AND id = $2`, orgID, assetID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.Asset{}, inventory.ErrNotFound
	}
	return a, err
}

func (s *Store) GetAssetVersions(ctx context.Context, orgID, assetID string) ([]inventory.AssetVersion, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, asset_id, organization_id, version, content_hash, source_hash, content_state, byte_size, retention_until, created_at, EXISTS(SELECT 1 FROM skill_contents c WHERE c.organization_id=asset_versions.organization_id AND c.sha256=asset_versions.content_hash AND (asset_versions.retention_until IS NULL OR asset_versions.retention_until>now()) AND (c.retention_until IS NULL OR c.retention_until>now()))
FROM asset_versions WHERE organization_id = $1 AND asset_id = $2 ORDER BY created_at DESC, id DESC`, orgID, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.AssetVersion
	for rows.Next() {
		var v inventory.AssetVersion
		if err := rows.Scan(&v.ID, &v.AssetID, &v.OrganizationID, &v.Version, &v.ContentHash, &v.SourceHash, &v.ContentState, &v.ByteSize, &v.RetentionUntil, &v.CreatedAt, &v.ContentAvailable); err != nil {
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
SELECT o.id, o.organization_id, o.endpoint_id, o.asset_id, o.asset_version_id, o.agent_product, o.source_scope, o.source_key, o.source_path, o.permission_state, o.state, o.metadata, o.first_seen_at, o.last_seen_at, COALESCE(e.hostname, '')
FROM endpoint_asset_observations o
LEFT JOIN endpoints e ON e.id = o.endpoint_id AND e.organization_id = o.organization_id
WHERE o.organization_id = $1 AND o.asset_id = $2`, orgID, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.EndpointAssetObservation
	for rows.Next() {
		var o inventory.EndpointAssetObservation
		var metadata []byte
		if err := rows.Scan(&o.ID, &o.OrganizationID, &o.EndpointID, &o.AssetID, &o.AssetVersionID, &o.AgentProduct, &o.SourceScope, &o.SourceKey, &o.SourcePath, &o.PermissionState, &o.State, &metadata, &o.FirstSeenAt, &o.LastSeenAt, &o.EndpointHostname); err != nil {
			return nil, err
		}
		if len(metadata) > 0 {
			_ = json.Unmarshal(metadata, &o.Metadata)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// endpointAssetSelect is shared by EndpointAssets and EndpointCoverage; the
// caller appends the condition that separates positive identifications from
// coverage gaps.
const endpointAssetSelect = `
SELECT a.id, a.asset_type, a.name, COALESCE(NULLIF(o.agent_product, ''), a.agent_product),
       o.source_scope, o.source_key, o.source_path,
       o.permission_state, o.state, o.metadata,
       COALESCE(v.version, ''), COALESCE(v.content_hash, ''), o.last_seen_at
FROM endpoint_asset_observations o
JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
LEFT JOIN asset_versions v ON v.id = o.asset_version_id
WHERE o.organization_id = $1 AND o.endpoint_id = $2 AND `

const (
	// A positive identification is still observed and was actually readable;
	// only these rows belong in the endpoint's asset view.
	endpointAssetsPositiveWhere = `o.state = 'observed' AND (o.permission_state = 'observed' OR o.permission_state = '')`
	// A coverage gap is something currently present but not successfully
	// identified (unreadable/unsupported/denied). Removed history is not part
	// of the host's current view.
	endpointAssetsCoverageWhere = `o.state = 'observed' AND o.permission_state <> 'observed' AND o.permission_state <> ''`
)

// EndpointAssets returns only the successfully identified assets for one
// endpoint with their scrubbed metadata and current version. A non-empty
// agentProduct narrows the result to one AI product.
func (s *Store) EndpointAssets(ctx context.Context, orgID, endpointID, agentProduct string) ([]inventory.EndpointAsset, error) {
	return s.queryEndpointAssets(ctx, orgID, endpointID, agentProduct, endpointAssetsPositiveWhere)
}

// EndpointCoverage returns the observations that are not successful
// identifications for one endpoint, using the same shape as EndpointAssets.
func (s *Store) EndpointCoverage(ctx context.Context, orgID, endpointID, agentProduct string) ([]inventory.EndpointAsset, error) {
	return s.queryEndpointAssets(ctx, orgID, endpointID, agentProduct, endpointAssetsCoverageWhere)
}

func (s *Store) queryEndpointAssets(ctx context.Context, orgID, endpointID, agentProduct, where string) ([]inventory.EndpointAsset, error) {
	args := []any{orgID, endpointID}
	if agentProduct != "" {
		args = append(args, agentProduct)
		where += fmt.Sprintf(` AND o.agent_product = $%d`, len(args))
	}
	rows, err := s.pool.Query(ctx, endpointAssetSelect+where+`
ORDER BY a.asset_type, a.name, o.source_scope, o.source_key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.EndpointAsset
	for rows.Next() {
		var a inventory.EndpointAsset
		var metadata []byte
		if err := rows.Scan(&a.AssetID, &a.AssetType, &a.Name, &a.AgentProduct, &a.SourceScope, &a.SourceKey,
			&a.SourcePath, &a.PermissionState, &a.State, &metadata, &a.Version, &a.ContentHash, &a.ObservedAt); err != nil {
			return nil, err
		}
		if len(metadata) > 0 {
			_ = json.Unmarshal(metadata, &a.Metadata)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// EndpointProducts aggregates each AI product's identified assets and coverage
// gaps for one endpoint. Observations without an agent_product are excluded
// because their ownership is unknown, not because they are safe.
//
// The reported product/adapter version comes only from the endpoint's own agent
// installation observation: asset_type = 'agent', still observed and readable,
// The legacy scalar product_version is set only when the reported values agree.
// Every snapshot item carries the product/adapter version in its metadata, so
// aggregating across all asset types by string comparison would let stale
// copies (1.9.0 > 1.10.0), tombstones or component rows win over the live
// installation.
func (s *Store) EndpointProducts(ctx context.Context, orgID, endpointID string) ([]inventory.EndpointProduct, error) {
	rows, err := s.pool.Query(ctx, `
WITH counted AS (
    SELECT agent_product,
           COUNT(DISTINCT asset_id) FILTER (
               WHERE state = 'observed' AND (permission_state = 'observed' OR permission_state = '')
           ) AS asset_count,
           COUNT(*) FILTER (
               WHERE state = 'observed' AND permission_state <> 'observed' AND permission_state <> ''
           ) AS coverage_count
    FROM endpoint_asset_observations
    WHERE organization_id = $1 AND endpoint_id = $2 AND agent_product <> ''
    GROUP BY agent_product
),
product_versions AS (
    SELECT o.agent_product,
           CASE WHEN COUNT(DISTINCT o.metadata->>'product_version') = 1
                THEN MIN(o.metadata->>'product_version') ELSE '' END AS product_version
    FROM endpoint_asset_observations o
    JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
    WHERE o.organization_id = $1 AND o.endpoint_id = $2 AND o.agent_product <> ''
      AND a.asset_type = 'agent'
      AND o.state = 'observed'
      AND (o.permission_state = 'observed' OR o.permission_state = '')
      AND COALESCE(o.metadata->>'install_evidence', 'true') <> 'false'
      AND COALESCE(o.metadata->>'install_version_conflict', 'false') <> 'true'
      AND COALESCE(o.metadata->>'product_version', '') <> ''
    GROUP BY o.agent_product
),
install_rows AS (
    SELECT o.agent_product, o.metadata->>'surface' AS surface,
           COALESCE(NULLIF(o.metadata->>'canonical_install_path', ''), NULLIF(o.metadata->>'install_path',''), o.source_path) AS install_path,
           CASE WHEN COALESCE(o.metadata->>'install_version_conflict', 'false') = 'true' THEN ''
                ELSE COALESCE(o.metadata->>'product_version','') END AS version
    FROM endpoint_asset_observations o
    JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
    WHERE o.organization_id = $1 AND o.endpoint_id = $2 AND o.agent_product <> ''
      AND a.asset_type = 'agent' AND o.state = 'observed'
      AND (o.permission_state = 'observed' OR o.permission_state = '')
      AND COALESCE(o.metadata->>'install_evidence','true') <> 'false'
      AND o.metadata->>'surface' IN ('cli', 'desktop')
),
canonical_installs AS (
    SELECT agent_product, surface, install_path,
           CASE WHEN count(DISTINCT NULLIF(version,'')) = 1
                THEN max(version) ELSE '' END AS version
    FROM install_rows
    WHERE install_path <> ''
    GROUP BY agent_product, surface, install_path
),
installations AS (
    SELECT agent_product,
           jsonb_agg(jsonb_build_object('surface',surface,'version',version,'install_path',install_path)
                     ORDER BY surface,install_path) AS entries
    FROM canonical_installs GROUP BY agent_product
),
adapter_versions AS (
    SELECT DISTINCT ON (o.agent_product)
           o.agent_product,
           o.metadata->>'adapter_version' AS adapter_version
    FROM endpoint_asset_observations o
    JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
    WHERE o.organization_id = $1 AND o.endpoint_id = $2 AND o.agent_product <> ''
      AND a.asset_type = 'agent'
      AND o.state = 'observed'
      AND (o.permission_state = 'observed' OR o.permission_state = '')
      AND COALESCE(o.metadata->>'adapter_version', '') <> ''
    ORDER BY o.agent_product, o.last_seen_at DESC, o.id DESC
)
SELECT c.agent_product,
       COALESCE(pv.product_version, ''),
       COALESCE(av.adapter_version, ''),
       c.asset_count,
       c.coverage_count,
       i.entries
FROM counted c
LEFT JOIN product_versions pv ON pv.agent_product = c.agent_product
LEFT JOIN adapter_versions av ON av.agent_product = c.agent_product
LEFT JOIN installations i ON i.agent_product = c.agent_product
ORDER BY c.agent_product`, orgID, endpointID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.EndpointProduct
	for rows.Next() {
		var p inventory.EndpointProduct
		var installations []byte
		if err := rows.Scan(&p.AgentProduct, &p.ProductVersion, &p.AdapterVersion, &p.AssetCount, &p.CoverageCount, &installations); err != nil {
			return nil, err
		}
		if len(installations) > 0 {
			if err := json.Unmarshal(installations, &p.Installations); err != nil {
				return nil, err
			}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ObservedScopes returns distinct source scopes that still have an observed
// observation for the endpoint. Removed-only scopes are excluded so a complete
// snapshot does not tombstone them again. The result is always narrowed to a
// single product: an empty product means the observations that never reported
// one (legacy Agents), never "every product on the endpoint".
func (s *Store) ObservedScopes(ctx context.Context, orgID, endpointID, agentProduct string) ([]string, error) {
	q := `
SELECT DISTINCT source_scope FROM endpoint_asset_observations
WHERE organization_id = $1 AND endpoint_id = $2 AND state = 'observed'`
	args := []any{orgID, endpointID, agentProduct}
	q += ` AND agent_product = $3`
	q += ` ORDER BY source_scope`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var scope string
		if err := rows.Scan(&scope); err != nil {
			return nil, err
		}
		out = append(out, scope)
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
// (endpoint_id, agent_product, source_scope, source_key), so the same scope/key
// can coexist for different AI products.
func (s *Store) UpsertAssetObservation(ctx context.Context, orgID string, asset inventory.Asset, version inventory.AssetVersion, obs inventory.EndpointAssetObservation) error {
	if !inventorywire.ValidText(orgID, asset.ID, asset.Name, string(asset.AssetType), asset.AgentProduct,
		obs.EndpointID, obs.AgentProduct, obs.SourceScope, obs.SourceKey, obs.SourcePath, obs.PermissionState,
		version.Version, version.ContentHash, version.SourceHash, version.ContentState) ||
		(asset.OwnerID != nil && !inventorywire.ValidText(*asset.OwnerID)) {
		return inventorywire.ErrInvalidText
	}
	metadata, err := inventorywire.MetadataJSON(obs.Metadata)
	if err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var assetID string
	if asset.ID == "" {
		if err := tx.QueryRow(ctx, `
INSERT INTO assets (organization_id, asset_type, name, agent_product, observed, approved, owner_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id`, orgID, string(asset.AssetType), asset.Name, asset.AgentProduct, asset.Observed, asset.Approved, asset.OwnerID).Scan(&assetID); err != nil {
			return err
		}
	} else {
		// 资产 ID 由内容/来源派生，不同组织可能相同；冲突时只允许同组织更新，
		// 否则视为跨租户冲突并拒绝（不得改写他组织的资产行）。
		//
		// 同一资产 ID 被不同产品观测时，保留已有产品的名称与归属，避免一个
		// 产品的观测把另一个产品的资产行改名/改归属；各产品的观测仍分别记录。
		if err := tx.QueryRow(ctx, `
INSERT INTO assets (id, organization_id, asset_type, name, agent_product, observed, approved, owner_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (id) DO UPDATE SET
  name = CASE
    WHEN assets.agent_product <> '' AND assets.agent_product <> EXCLUDED.agent_product
    THEN assets.name ELSE EXCLUDED.name END,
  agent_product = CASE
    WHEN assets.agent_product = '' THEN EXCLUDED.agent_product
    ELSE assets.agent_product END,
  observed = EXCLUDED.observed,
  updated_at = now()
WHERE assets.organization_id = EXCLUDED.organization_id
RETURNING id`, asset.ID, orgID, string(asset.AssetType), asset.Name, asset.AgentProduct, asset.Observed, asset.Approved, asset.OwnerID).Scan(&assetID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return inventory.ErrNotFound
			}
			return err
		}
	}

	// Assets without any version identity (plain installs) must not create an
	// empty version row: that produced blank "version" tables in the console.
	var versionID string
	if version.Version != "" || version.ContentHash != "" || version.SourceHash != "" {
		if err := tx.QueryRow(ctx, `
INSERT INTO asset_versions (organization_id, asset_id, version, content_hash, source_hash, content_state, byte_size)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (organization_id, asset_id, content_hash, source_hash) DO UPDATE
  SET version = EXCLUDED.version,
      content_state = EXCLUDED.content_state,
      byte_size = EXCLUDED.byte_size
RETURNING id`, orgID, assetID, version.Version, version.ContentHash, version.SourceHash, version.ContentState, version.ByteSize).Scan(&versionID); err != nil {
			return err
		}
	}

	// 内容可能先于快照上传：快照入库后把同哈希的 Skill 内容回填到资产版本。
	if versionID != "" {
		if _, err := tx.Exec(ctx, `
UPDATE skill_contents SET asset_version_id = $1
WHERE organization_id = $2 AND sha256 = $3 AND asset_version_id IS NULL`,
			versionID, orgID, version.ContentHash); err != nil {
			return err
		}
		// The archive size lives with the uploaded content; keep the version row
		// in step instead of reporting 0 bytes.
		if _, err := tx.Exec(ctx, `
UPDATE asset_versions v SET byte_size = sc.byte_size
FROM skill_contents sc
WHERE v.id = $1 AND sc.organization_id = $2 AND sc.sha256 = $3`,
			versionID, orgID, version.ContentHash); err != nil {
			return err
		}
	}

	var versionArg *string
	if versionID != "" {
		versionArg = &versionID
	}
	_, err = tx.Exec(ctx, `
INSERT INTO endpoint_asset_observations
  (organization_id, endpoint_id, agent_product, asset_id, asset_version_id, source_scope, source_key, source_path, permission_state, state, metadata, first_seen_at, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'observed', $10::jsonb, now(), now())
ON CONFLICT (endpoint_id, agent_product, source_scope, source_key) DO UPDATE
  SET asset_id = EXCLUDED.asset_id, asset_version_id = EXCLUDED.asset_version_id,
      source_path = EXCLUDED.source_path, permission_state = EXCLUDED.permission_state,
      metadata = EXCLUDED.metadata, state = 'observed', last_seen_at = now()`,
		orgID, obs.EndpointID, obs.AgentProduct, assetID, versionArg, obs.SourceScope, obs.SourceKey, obs.SourcePath, obs.PermissionState, metadata)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// TombstoneAbsentObservations marks observations of
// (endpoint, agent_product, source_scope) not present in presentSourceKeys as
// removed. The update is always narrowed to one product: an empty agentProduct
// means the observations that never reported one (legacy Agents), never
// "every product on the endpoint".
func (s *Store) TombstoneAbsentObservations(ctx context.Context, orgID, endpointID, agentProduct, sourceScope string, presentSourceKeys []string) error {
	q := `
UPDATE endpoint_asset_observations
SET state = 'removed'
WHERE organization_id = $1 AND endpoint_id = $2 AND source_scope = $3
  AND NOT (source_key = ANY($4::text[]))
  AND agent_product = $5`
	args := []any{orgID, endpointID, sourceScope, presentSourceKeys, agentProduct}
	_, err := s.pool.Exec(ctx, q, args...)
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
