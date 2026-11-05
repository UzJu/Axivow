-- +goose Up
-- Idle summary sweep and PostgreSQL FTS for memory relevance. The generated
-- tsvector stays derived from the bounded projection and never stores native
-- payload or unredacted source text.
ALTER TABLE runtime_judgment_settings
  ADD COLUMN IF NOT EXISTS summary_idle_timeout_seconds integer NOT NULL DEFAULT 1800;

ALTER TABLE runtime_session_memory_events
  ADD COLUMN IF NOT EXISTS search tsvector GENERATED ALWAYS AS (
    to_tsvector('simple',
      coalesce(excerpt, '') || ' ' ||
      coalesce(tool_name, '') || ' ' ||
      coalesce(path_dir, '') || ' ' ||
      coalesce(url_host, '') || ' ' ||
      coalesce(command_digest, ''))
  ) STORED;

CREATE INDEX IF NOT EXISTS runtime_session_memory_events_search_idx
  ON runtime_session_memory_events USING GIN (search);

-- +goose Down
DROP INDEX IF EXISTS runtime_session_memory_events_search_idx;
ALTER TABLE runtime_session_memory_events DROP COLUMN IF EXISTS search;
ALTER TABLE runtime_judgment_settings DROP COLUMN IF EXISTS summary_idle_timeout_seconds;
