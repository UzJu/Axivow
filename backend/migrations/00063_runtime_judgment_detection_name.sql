-- +goose Up
-- 语义检测的简短中文名随研判结果保存，供会话/告警详情直接展示。
ALTER TABLE runtime_judgments ADD COLUMN IF NOT EXISTS detection_name text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE runtime_judgments DROP COLUMN IF EXISTS detection_name;
