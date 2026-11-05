-- +goose Up
ALTER TABLE runtime_judgment_settings
    ADD COLUMN IF NOT EXISTS context_profile text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS content_sources jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE runtime_judgment_settings
    DROP COLUMN IF EXISTS content_sources,
    DROP COLUMN IF EXISTS context_profile;
