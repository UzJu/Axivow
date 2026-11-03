-- +goose Up
INSERT INTO permissions (code) VALUES ('runtime:judgment_read'), ('runtime:judgment_run') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name IN ('platform_admin', 'security_admin', 'security_analyst')
  AND p.code IN ('runtime:judgment_read', 'runtime:judgment_run')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE code IN ('runtime:judgment_read', 'runtime:judgment_run'));
DELETE FROM permissions WHERE code IN ('runtime:judgment_read', 'runtime:judgment_run');
