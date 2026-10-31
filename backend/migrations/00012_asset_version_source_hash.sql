-- +goose Up
-- Config-derived assets (MCP, model endpoints, prompts, hooks) have no
-- uploaded content, but they do have a source artifact hash. Persist it so a
-- config change produces a new version row instead of an empty one.
ALTER TABLE asset_versions ADD COLUMN IF NOT EXISTS source_hash text NOT NULL DEFAULT '';

-- +goose StatementBegin
DO $$
DECLARE
    cname text;
BEGIN
    SELECT conname INTO cname
    FROM pg_constraint
    WHERE conrelid = 'asset_versions'::regclass
      AND contype = 'u'
      AND pg_get_constraintdef(oid) LIKE '%(organization_id, asset_id, content_hash)%';
    IF cname IS NOT NULL THEN
        EXECUTE format('ALTER TABLE asset_versions DROP CONSTRAINT %I', cname);
    END IF;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'asset_versions_org_asset_content_source_key'
    ) THEN
        ALTER TABLE asset_versions
            ADD CONSTRAINT asset_versions_org_asset_content_source_key
            UNIQUE (organization_id, asset_id, content_hash, source_hash);
    END IF;
END $$;
-- +goose StatementEnd

CREATE INDEX IF NOT EXISTS asset_versions_asset_created_idx
    ON asset_versions (organization_id, asset_id, created_at DESC);

-- +goose Down
DROP INDEX IF EXISTS asset_versions_asset_created_idx;
ALTER TABLE asset_versions DROP CONSTRAINT IF EXISTS asset_versions_org_asset_content_source_key;
-- +goose StatementBegin
DO $$
BEGIN
    -- Only restore the narrower key when no source-version history exists.
    IF NOT EXISTS (
        SELECT 1 FROM asset_versions
        GROUP BY organization_id, asset_id, content_hash
        HAVING count(*) > 1
    ) THEN
        ALTER TABLE asset_versions
            ADD CONSTRAINT asset_versions_organization_id_asset_id_content_hash_key
            UNIQUE (organization_id, asset_id, content_hash);
    END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE asset_versions DROP COLUMN IF EXISTS source_hash;
