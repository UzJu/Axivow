-- +goose Up
-- 语义检测启用后规则告警强制关闭；旧开关不再作为组织配置暴露。
ALTER TABLE runtime_judgment_settings DROP COLUMN IF EXISTS rule_alerts_enabled;

-- +goose Down
ALTER TABLE runtime_judgment_settings ADD COLUMN IF NOT EXISTS rule_alerts_enabled boolean NOT NULL DEFAULT true;
