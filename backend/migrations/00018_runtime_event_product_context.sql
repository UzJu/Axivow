-- +goose Up
-- +goose StatementBegin
-- 多产品运行时事件需要保留产品版本、原生关联 ID、run 归属与逐字段可观察性，
-- 否则 Span 派生只能退回按工具名推断，缺失字段也容易被误读为"已检查"。
ALTER TABLE runtime_events
    ADD COLUMN IF NOT EXISTS product_version       text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS adapter_version       text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS native_agent_id       text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS native_tool_id        text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS native_schema_version text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS session_run_id        text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS field_coverage        jsonb;

CREATE INDEX IF NOT EXISTS runtime_events_session_run_idx
    ON runtime_events (organization_id, session_id, session_run_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_events_session_run_idx;

ALTER TABLE runtime_events
    DROP COLUMN IF EXISTS product_version,
    DROP COLUMN IF EXISTS adapter_version,
    DROP COLUMN IF EXISTS native_agent_id,
    DROP COLUMN IF EXISTS native_tool_id,
    DROP COLUMN IF EXISTS native_schema_version,
    DROP COLUMN IF EXISTS session_run_id,
    DROP COLUMN IF EXISTS field_coverage;
-- +goose StatementEnd
