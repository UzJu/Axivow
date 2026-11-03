-- +goose Up
-- +goose StatementBegin
-- Relevance retrieval filters by the current action's command digest. The
-- existing partial indexes cover tool/path/host; this adds the same shape for
-- command families without indexing empty digests.
CREATE INDEX runtime_session_memory_events_command_idx
    ON runtime_session_memory_events (organization_id, session_id, command_digest)
    WHERE command_digest <> '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_session_memory_events_command_idx;
-- +goose StatementEnd
