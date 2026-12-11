-- +goose Up
-- 安装密钥从每组织一条扩展为每 (组织, 部门) 一条；department 为空表示组织级密钥。
DROP INDEX IF EXISTS install_keys_active_org_idx;

CREATE UNIQUE INDEX IF NOT EXISTS install_keys_active_scope_idx
    ON enrollment_tokens (organization_id, COALESCE(device_group_id::text, ''))
    WHERE kind = 'install' AND revoked_at IS NULL;

-- +goose Down
DROP INDEX IF EXISTS install_keys_active_scope_idx;

CREATE UNIQUE INDEX IF NOT EXISTS install_keys_active_org_idx
    ON enrollment_tokens (organization_id)
    WHERE kind = 'install' AND revoked_at IS NULL;
