-- +goose Up
-- AI 研判为每次检测生成一个简短中文名称，供告警列表直接展示。
-- 规则告警的名称来自 builtin_rules 目录，此列保持为空。
ALTER TABLE runtime_alerts ADD COLUMN IF NOT EXISTS detection_name text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE runtime_alerts DROP COLUMN IF EXISTS detection_name;
