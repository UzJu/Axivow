-- +goose Up
-- +goose StatementBegin
-- Agent token 作用域与轮换元数据。scope 为空数组表示沿用迁移前的全量能力，
-- 不能据此推断最小权限；token 轮换/过期时间留空表示未启用轮换或未设置过期。
ALTER TABLE agent_installations
    ADD COLUMN IF NOT EXISTS scopes           text[]      NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS token_rotated_at timestamptz,
    ADD COLUMN IF NOT EXISTS token_expires_at timestamptz;

CREATE INDEX IF NOT EXISTS agent_installations_token_expires_idx
    ON agent_installations (token_expires_at)
    WHERE token_expires_at IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS agent_installations_token_expires_idx;
ALTER TABLE agent_installations
    DROP COLUMN IF EXISTS token_expires_at,
    DROP COLUMN IF EXISTS token_rotated_at,
    DROP COLUMN IF EXISTS scopes;
-- +goose StatementEnd
