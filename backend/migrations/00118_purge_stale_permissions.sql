-- +goose Up
-- 00112 移除了工具/数据授权功能，但历史 bootstrap 写入的权限码与角色关联仍留在
-- permissions / role_permissions 中：GET /roles 因此返回代码未注册的 tools:read、
-- tools:write，按其全量列表创建 OpenAPI 密钥会被 invalid_scope 拒绝。此处清理存量
-- 数据；全新库由当前 bootstrap 直接种入已注册权限，不包含这两行。
DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE code IN ('tools:read', 'tools:write'));
DELETE FROM permissions WHERE code IN ('tools:read', 'tools:write');

-- +goose Down
-- 仅恢复旧版权限码与角色关联（工具授权表和数据已在 00112 删除，无法恢复）。
INSERT INTO permissions (code) VALUES ('tools:read') ON CONFLICT DO NOTHING;
INSERT INTO permissions (code) VALUES ('tools:write') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
CROSS JOIN permissions p
WHERE (r.name IN ('platform_admin', 'security_admin') AND p.code IN ('tools:read', 'tools:write'))
   OR (r.name IN ('security_analyst', 'endpoint_admin') AND p.code = 'tools:read')
ON CONFLICT DO NOTHING;
