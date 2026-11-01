-- +goose Up
INSERT INTO permissions (code) VALUES ('models:read'), ('models:test') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'platform_admin' AND p.code IN ('models:read','models:test')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM permissions WHERE code IN ('models:read','models:test');
