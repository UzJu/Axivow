-- +goose Up
CREATE TABLE IF NOT EXISTS local_uninstall_challenges (
    installation_id text NOT NULL REFERENCES agent_installations(installation_id) ON DELETE CASCADE,
    nonce bytea NOT NULL CHECK (octet_length(nonce) = 32),
    PRIMARY KEY (installation_id, nonce)
);
ALTER TABLE control_actions ADD COLUMN IF NOT EXISTS uninstall_installation_id text;

-- +goose Down
ALTER TABLE control_actions DROP COLUMN uninstall_installation_id;
DROP TABLE local_uninstall_challenges;
