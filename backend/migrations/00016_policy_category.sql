-- +goose Up
ALTER TABLE policies ADD COLUMN IF NOT EXISTS category text NOT NULL DEFAULT 'runtime';
CREATE INDEX IF NOT EXISTS policies_org_category_idx ON policies (organization_id, category);
-- +goose Down
DROP INDEX IF EXISTS policies_org_category_idx;
ALTER TABLE policies DROP COLUMN IF EXISTS category;
