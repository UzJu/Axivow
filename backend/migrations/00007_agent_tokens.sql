-- +goose Up
-- +goose StatementBegin
-- Per-Agent Bearer token: only the SHA-256 hash is persisted. The column is
-- nullable so revoking an endpoint can clear it (multiple NULLs are allowed
-- under a UNIQUE constraint).
ALTER TABLE agent_installations ADD COLUMN IF NOT EXISTS token_hash text UNIQUE;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE agent_installations DROP COLUMN IF EXISTS token_hash;
-- +goose StatementEnd
