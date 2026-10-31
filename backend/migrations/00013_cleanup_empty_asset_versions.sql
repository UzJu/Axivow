-- +goose Up
-- Earlier backends created an empty asset_versions row for every asset,
-- including installs and config-derived assets with no content/source hash.
-- The console now filters them, but they still inflate history and joins.
-- Delete only rows that carry no identity and are no longer referenced.
DELETE FROM asset_versions v
WHERE v.version = ''
  AND v.content_hash = ''
  AND v.source_hash = ''
  AND NOT EXISTS (
      SELECT 1 FROM endpoint_asset_observations o
      WHERE o.asset_version_id = v.id
  )
  AND NOT EXISTS (
      SELECT 1 FROM skill_contents sc
      WHERE sc.asset_version_id = v.id
  );

-- +goose Down
-- Data cleanup is intentionally not reversible.
SELECT 1;
