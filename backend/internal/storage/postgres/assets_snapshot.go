package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// markInventoryRollupDirty 在写入事务内标记 (endpoint, product) 需要重算汇总。
// 重复标记只递增版本号，投影器用版本号栅栏避免删除并发期间的新标记。
func markInventoryRollupDirty(ctx context.Context, tx pgx.Tx, orgID, endpointID, agentProduct string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO inventory_rollup_dirty (organization_id, endpoint_id, agent_product)
VALUES ($1, $2, $3)
ON CONFLICT (organization_id, endpoint_id, agent_product) DO UPDATE
  SET version = inventory_rollup_dirty.version + 1, updated_at = now()`,
		orgID, endpointID, agentProduct)
	return err
}

// upsertAssetTx 是原 UpsertAssetObservation 中的资产 upsert 段（含跨租户冲突
// 拒绝与"保留已有产品归属"语义）。
func upsertAssetTx(ctx context.Context, tx pgx.Tx, orgID string, asset inventory.Asset) (string, error) {
	var assetID string
	if asset.ID == "" {
		if err := tx.QueryRow(ctx, `
INSERT INTO assets (organization_id, asset_type, name, agent_product, observed, approved, owner_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id`, orgID, string(asset.AssetType), asset.Name, asset.AgentProduct, asset.Observed, asset.Approved, asset.OwnerID).Scan(&assetID); err != nil {
			return "", err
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
  asset_type = CASE
    WHEN assets.asset_type = 'unknown' AND EXCLUDED.asset_type <> 'unknown'
    THEN EXCLUDED.asset_type ELSE assets.asset_type END,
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
				return "", inventory.ErrNotFound
			}
			return "", err
		}
	}
	return assetID, nil
}

// upsertAssetVersionTx 是原 UpsertAssetObservation 中的版本 upsert 与
// skill_contents 回填段。
func upsertAssetVersionTx(ctx context.Context, tx pgx.Tx, orgID, assetID string, version inventory.AssetVersion) (string, error) {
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
			return "", err
		}
	}

	// 内容可能先于快照上传：快照入库后把同哈希的 Skill 内容回填到资产版本。
	if versionID != "" {
		if _, err := tx.Exec(ctx, `
UPDATE skill_contents SET asset_version_id = $1
WHERE organization_id = $2 AND sha256 = $3 AND asset_version_id IS NULL`,
			versionID, orgID, version.ContentHash); err != nil {
			return "", err
		}
		// The archive size lives with the uploaded content; keep the version row
		// in step instead of reporting 0 bytes.
		if _, err := tx.Exec(ctx, `
UPDATE asset_versions v SET byte_size = sc.byte_size
FROM skill_contents sc
WHERE v.id = $1 AND sc.organization_id = $2 AND sc.sha256 = $3`,
			versionID, orgID, version.ContentHash); err != nil {
			return "", err
		}
	}
	return versionID, nil
}

// upsertObservationTx 是原 UpsertAssetObservation 中的 metadata 序列化与
// 观测 upsert 段。
func upsertObservationTx(ctx context.Context, tx pgx.Tx, orgID, endpointID string, obs inventory.EndpointAssetObservation, assetID, versionID string) error {
	var versionArg *string
	if versionID != "" {
		versionArg = &versionID
	}
	metadata, err := json.Marshal(obs.Metadata)
	if err != nil {
		return err
	}
	if len(metadata) == 0 {
		metadata = []byte("{}")
	}
	_, err = tx.Exec(ctx, `
INSERT INTO endpoint_asset_observations
  (organization_id, endpoint_id, agent_product, asset_id, asset_version_id, source_scope, source_key, source_path, permission_state, state, metadata, first_seen_at, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'observed', $10::jsonb, now(), now())
ON CONFLICT (endpoint_id, agent_product, source_scope, source_key) DO UPDATE
  SET asset_id = EXCLUDED.asset_id, asset_version_id = EXCLUDED.asset_version_id,
      source_path = EXCLUDED.source_path, permission_state = EXCLUDED.permission_state,
      metadata = EXCLUDED.metadata, state = 'observed', last_seen_at = now()`,
		orgID, endpointID, obs.AgentProduct, assetID, versionArg, obs.SourceScope, obs.SourceKey, obs.SourcePath, obs.PermissionState, metadata)
	return err
}

func tombstoneAbsentTx(ctx context.Context, tx pgx.Tx, orgID, endpointID, agentProduct, sourceScope string, presentSourceKeys []string) error {
	_, err := tx.Exec(ctx, `
UPDATE endpoint_asset_observations
SET state = 'removed'
WHERE organization_id = $1 AND endpoint_id = $2 AND source_scope = $3
  AND NOT (source_key = ANY($4::text[]))
  AND agent_product = $5`,
		orgID, endpointID, sourceScope, presentSourceKeys, agentProduct)
	return err
}

// ApplyAssetSnapshot 在一个事务内写入全部观测与墓碑，然后按产品标记脏桶。
// 不调用 endpoint_inventory_rollup_sync：汇总由 Worker 异步投影。
func (s *Store) ApplyAssetSnapshot(ctx context.Context, orgID, endpointID string, in inventory.AssetSnapshotWrite) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	for _, item := range in.Observations {
		assetID, err := upsertAssetTx(ctx, tx, orgID, item.Asset)
		if err != nil {
			return err
		}
		versionID, err := upsertAssetVersionTx(ctx, tx, orgID, assetID, item.Version)
		if err != nil {
			return err
		}
		if err := upsertObservationTx(ctx, tx, orgID, endpointID, item.Observation, assetID, versionID); err != nil {
			return err
		}
	}
	for _, t := range in.Tombstones {
		if err := tombstoneAbsentTx(ctx, tx, orgID, endpointID, t.AgentProduct, t.SourceScope, t.PresentSourceKeys); err != nil {
			return err
		}
	}
	for _, product := range in.Products {
		if err := markInventoryRollupDirty(ctx, tx, orgID, endpointID, product); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
