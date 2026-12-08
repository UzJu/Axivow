-- +goose Up
-- 删除终端：仅允许删除已撤销或已卸载的端点记录（服务端强制）。撤销/卸载
-- 使设备令牌立即失效；删除随后永久清理其派生资产、会话与运行时事件。
INSERT INTO permissions (code) VALUES ('endpoints:delete') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name IN ('platform_admin', 'endpoint_admin') AND p.code = 'endpoints:delete'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE code = 'endpoints:delete');
DELETE FROM permissions WHERE code = 'endpoints:delete';
