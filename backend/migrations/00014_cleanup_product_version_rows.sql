-- +goose Up
-- Older agents used ProductVersion as the asset Version for install assets.
-- Those rows have no content or source identity and no observation references
-- after the 0.3.0 rescan; they are not asset versions and must not linger.
DELETE FROM asset_versions v
WHERE v.content_hash = ''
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
