-- +goose Up
-- 控制台研判状态汇总按组织 + 时间窗口聚合；已有索引都以 session_id 或
-- alert_id 为首列，无法支撑该查询。
CREATE INDEX IF NOT EXISTS runtime_judgments_org_created_idx
    ON runtime_judgments (organization_id, created_at DESC);

-- +goose Down
DROP INDEX IF EXISTS runtime_judgments_org_created_idx;
