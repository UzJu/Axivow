-- +goose Up
-- 按 agent_product 覆盖检测计划。每行为完整计划快照（不是与基础计划的零值合并）；
-- 空对象表示所有产品沿用基础 detection_plan。
ALTER TABLE runtime_judgment_settings
    ADD COLUMN IF NOT EXISTS detection_product_plans jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE runtime_judgment_settings
    DROP COLUMN IF EXISTS detection_product_plans;
