-- +goose Up
-- 引用目录权限：能编辑研判、委派、工具授权和审计保留的角色需要读取
-- 模型 Profile、用户、Agent 与端点的最小引用字段来渲染选择器。
INSERT INTO permissions (code) VALUES ('references:read') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name IN ('platform_admin', 'security_admin') AND p.code = 'references:read'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE code = 'references:read');
DELETE FROM permissions WHERE code = 'references:read';
