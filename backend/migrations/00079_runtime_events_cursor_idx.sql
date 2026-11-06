-- +goose Up
-- SSE 续传使用 (observed_at, sequence, id) 稳定全序；id 只用于同时间同序号的
-- 确定性排序，不冒充原生 event_id。
CREATE INDEX IF NOT EXISTS runtime_events_session_cursor_idx
    ON runtime_events (organization_id, session_id, observed_at, sequence, id);

-- +goose Down
DROP INDEX IF EXISTS runtime_events_session_cursor_idx;
