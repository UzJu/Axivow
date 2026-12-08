-- +goose Up
-- 安装密钥：可复用、不限台数的端点安装凭据。仍存于 enrollment_tokens，
-- 与一次性注册码共用原子消费逻辑；额外保存可展示的前缀和加密后的完整值，
-- 只有 platform_admin 能读取。max_uses=0 表示不限次数，expires_at 为远期。
ALTER TABLE enrollment_tokens
    ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'one_time',
    ADD COLUMN IF NOT EXISTS name text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS prefix text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS secret_ciphertext text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_used_at timestamptz;

-- 每个组织最多一条有效安装密钥；轮换时先吊销旧行再写入新行。
CREATE UNIQUE INDEX IF NOT EXISTS install_keys_active_org_idx
    ON enrollment_tokens (organization_id)
    WHERE kind = 'install' AND revoked_at IS NULL;

INSERT INTO permissions (code) VALUES ('install_keys:write')
ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'platform_admin' AND p.code = 'install_keys:write'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE code = 'install_keys:write');
DELETE FROM permissions WHERE code = 'install_keys:write';
DROP INDEX IF EXISTS install_keys_active_org_idx;
ALTER TABLE enrollment_tokens
    DROP COLUMN IF EXISTS last_used_at,
    DROP COLUMN IF EXISTS secret_ciphertext,
    DROP COLUMN IF EXISTS prefix,
    DROP COLUMN IF EXISTS name,
    DROP COLUMN IF EXISTS kind;
