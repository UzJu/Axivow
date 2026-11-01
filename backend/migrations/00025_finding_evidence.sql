-- +goose Up
-- 为 finding 增加可复核的规则证据：规则 ID、命中片段、列范围和脱敏标记。
-- 旧数据使用默认空值，保持兼容。
ALTER TABLE findings
    ADD COLUMN rule_id text NOT NULL DEFAULT '',
    ADD COLUMN quote text NOT NULL DEFAULT '',
    ADD COLUMN column_start integer,
    ADD COLUMN column_end integer,
    ADD COLUMN evidence_redacted boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE findings
    DROP COLUMN IF EXISTS evidence_redacted,
    DROP COLUMN IF EXISTS column_end,
    DROP COLUMN IF EXISTS column_start,
    DROP COLUMN IF EXISTS quote,
    DROP COLUMN IF EXISTS rule_id;
