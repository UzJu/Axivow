-- +goose Up
INSERT INTO permissions (code) VALUES ('gateway:read'), ('gateway:write') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name IN ('platform_admin', 'security_admin') AND p.code IN ('gateway:read', 'gateway:write')
ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'security_analyst' AND p.code = 'gateway:read'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE code IN ('gateway:read', 'gateway:write'));
DELETE FROM permissions WHERE code IN ('gateway:read', 'gateway:write');
