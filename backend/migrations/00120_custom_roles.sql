-- +goose Up
-- 自定义角色：角色归属组织，内置角色由启动同步与迁移共同维护；自定义角色
-- 通过管理 API 创建。原全局 name 唯一约束改为组织内唯一。
ALTER TABLE roles ADD COLUMN organization_id uuid REFERENCES organizations(id) ON DELETE CASCADE;
UPDATE roles SET organization_id = (SELECT id FROM organizations ORDER BY created_at ASC LIMIT 1);
ALTER TABLE roles ALTER COLUMN organization_id SET NOT NULL;
ALTER TABLE roles ADD COLUMN is_builtin boolean NOT NULL DEFAULT false;
UPDATE roles SET is_builtin = true
WHERE name IN ('platform_admin', 'security_admin', 'security_analyst', 'endpoint_admin', 'viewer');
ALTER TABLE roles ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE roles ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE roles DROP CONSTRAINT IF EXISTS roles_name_key;
ALTER TABLE roles ADD CONSTRAINT roles_organization_id_name_key UNIQUE (organization_id, name);
CREATE INDEX roles_organization_idx ON roles (organization_id);

INSERT INTO permissions (code) VALUES ('roles:write') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'platform_admin' AND p.code = 'roles:write'
ON CONFLICT DO NOTHING;

-- +goose Down
-- 回退到全局唯一角色名模型无法保留组织级自定义角色，先移除它们。
DELETE FROM roles WHERE is_builtin = false;
DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE code = 'roles:write');
DELETE FROM permissions WHERE code = 'roles:write';
DROP INDEX IF EXISTS roles_organization_idx;
ALTER TABLE roles DROP CONSTRAINT IF EXISTS roles_organization_id_name_key;
ALTER TABLE roles ADD CONSTRAINT roles_name_key UNIQUE (name);
ALTER TABLE roles DROP COLUMN IF EXISTS updated_at;
ALTER TABLE roles DROP COLUMN IF EXISTS created_at;
ALTER TABLE roles DROP COLUMN IF EXISTS is_builtin;
ALTER TABLE roles DROP COLUMN IF EXISTS organization_id;
