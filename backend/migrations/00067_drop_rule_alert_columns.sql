-- +goose Up
-- 运行时内置规则告警已退役；告警只由 AI 语义检测产生。规则目录相关的
-- rule_id/rule_severity/rule_mode 列不再有写入方，直接移除。
ALTER TABLE runtime_alerts DROP COLUMN IF EXISTS rule_id;
ALTER TABLE runtime_alerts DROP COLUMN IF EXISTS rule_severity;
ALTER TABLE runtime_alerts DROP COLUMN IF EXISTS rule_mode;

-- +goose Down
ALTER TABLE runtime_alerts ADD COLUMN IF NOT EXISTS rule_id text NOT NULL DEFAULT '';
ALTER TABLE runtime_alerts ADD COLUMN IF NOT EXISTS rule_severity text NOT NULL DEFAULT '';
ALTER TABLE runtime_alerts ADD COLUMN IF NOT EXISTS rule_mode text NOT NULL DEFAULT '';
