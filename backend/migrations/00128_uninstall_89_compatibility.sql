-- +goose Up
-- Older checkouts used version 89 for different migrations. Goose records the
-- number without the filename. Fill in the uninstall DDL on version-only DBs.
CREATE TABLE IF NOT EXISTS local_uninstall_challenges (
    installation_id text NOT NULL REFERENCES agent_installations(installation_id) ON DELETE CASCADE,
    nonce bytea NOT NULL CHECK (octet_length(nonce) = 32),
    PRIMARY KEY (installation_id, nonce)
);
ALTER TABLE control_actions ADD COLUMN IF NOT EXISTS uninstall_installation_id text;

-- +goose Down
-- The same objects also exist on databases that applied uninstall migration 89.
-- Keep them when rolling back this compatibility migration.
SELECT 1;
