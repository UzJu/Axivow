-- +goose Up
-- +goose StatementBegin
-- 系统管理 → OpenAPI 密钥。服务端只保存 secret 的 SHA-256，完整密钥
-- axo_<key_id>_<secret> 只在创建响应返回一次。key_id 全局唯一，便于审计检索；
-- 名称在同一组织内唯一。所有读取/修改/删除查询必须带 organization_id。
CREATE TABLE openapi_keys (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name            text        NOT NULL,
    description     text        NOT NULL DEFAULT '',
    key_id          text        NOT NULL,
    secret_hash     text        NOT NULL,
    scopes          text[]      NOT NULL DEFAULT '{}',
    disabled_at     timestamptz,
    expires_at      timestamptz,
    last_used_at    timestamptz,
    created_by_id   text        NOT NULL DEFAULT '',
    created_by_name text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX openapi_keys_organization_name_idx
    ON openapi_keys (organization_id, name);
CREATE UNIQUE INDEX openapi_keys_key_id_idx
    ON openapi_keys (key_id);
-- 密钥列表按创建时间倒序分页。
CREATE INDEX openapi_keys_organization_created_idx
    ON openapi_keys (organization_id, created_at DESC);
-- +goose StatementEnd

-- 新权限码只授予内置 platform_admin；其他内置角色不追加。
INSERT INTO permissions (code) VALUES ('openapi_keys:read'), ('openapi_keys:write')
ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'platform_admin' AND p.code IN ('openapi_keys:read', 'openapi_keys:write')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE code IN ('openapi_keys:read', 'openapi_keys:write'));
DELETE FROM permissions WHERE code IN ('openapi_keys:read', 'openapi_keys:write');
DROP TABLE IF EXISTS openapi_keys;
