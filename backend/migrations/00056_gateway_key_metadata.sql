-- +goose Up
ALTER TABLE gateway_keys ADD COLUMN IF NOT EXISTS key_name text NOT NULL DEFAULT '';
ALTER TABLE gateway_keys ADD COLUMN IF NOT EXISTS key_group text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS gateway_keys_group_idx ON gateway_keys (key_group, app_id);

-- +goose Down
DROP INDEX IF EXISTS gateway_keys_group_idx;
ALTER TABLE gateway_keys DROP COLUMN IF EXISTS key_group;
ALTER TABLE gateway_keys DROP COLUMN IF EXISTS key_name;
