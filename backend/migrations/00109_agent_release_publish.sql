-- +goose Up
-- Agent 制品发布：控制台上传发布包（release-index + 制品）。只授予
-- platform_admin；清单查询与制品下载保持公开只读，不需要该权限。
INSERT INTO permissions (code) VALUES ('agent_releases:write')
ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'platform_admin' AND p.code = 'agent_releases:write'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE code = 'agent_releases:write');
DELETE FROM permissions WHERE code = 'agent_releases:write';
