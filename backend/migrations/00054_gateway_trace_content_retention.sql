-- +goose Up
-- Retention scans delete captured bodies by created_at; the primary key is
-- (trace_id, created_at), so without this index an hourly purge would scan
-- every partition. The index is partitioned with the table.
CREATE INDEX IF NOT EXISTS gateway_trace_content_created_idx
    ON gateway_trace_content (created_at);

-- +goose Down
DROP INDEX IF EXISTS gateway_trace_content_created_idx;
