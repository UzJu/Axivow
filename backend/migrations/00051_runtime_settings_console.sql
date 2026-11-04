-- +goose Up
-- Organization-level runtime security settings. The console owns these values;
-- YAML keeps only deployment defaults used when an organization has no row.
ALTER TABLE runtime_judgment_settings
  ADD COLUMN IF NOT EXISTS profile_id text NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS data_policy text NOT NULL DEFAULT 'metadata_only',
  ADD COLUMN IF NOT EXISTS max_events integer NOT NULL DEFAULT 40,
  ADD COLUMN IF NOT EXISTS max_input_tokens integer NOT NULL DEFAULT 8000,
  ADD COLUMN IF NOT EXISTS session_memory_enabled boolean NOT NULL DEFAULT false,
  ADD COLUMN IF NOT EXISTS session_memory_recent_window_events integer NOT NULL DEFAULT 20,
  ADD COLUMN IF NOT EXISTS session_memory_relevance_limit integer NOT NULL DEFAULT 20,
  ADD COLUMN IF NOT EXISTS session_memory_max_input_tokens integer NOT NULL DEFAULT 12000,
  ADD COLUMN IF NOT EXISTS summary_enabled boolean NOT NULL DEFAULT false,
  ADD COLUMN IF NOT EXISTS summary_profile_id text NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS summary_segment_events integer NOT NULL DEFAULT 50,
  ADD COLUMN IF NOT EXISTS summary_segment_bytes integer NOT NULL DEFAULT 65536,
  ADD COLUMN IF NOT EXISTS summary_max_calls_per_session integer NOT NULL DEFAULT 40,
  ADD COLUMN IF NOT EXISTS summary_max_input_tokens integer NOT NULL DEFAULT 12000;

-- +goose Down
ALTER TABLE runtime_judgment_settings
  DROP COLUMN IF EXISTS summary_max_input_tokens,
  DROP COLUMN IF EXISTS summary_max_calls_per_session,
  DROP COLUMN IF EXISTS summary_segment_bytes,
  DROP COLUMN IF EXISTS summary_segment_events,
  DROP COLUMN IF EXISTS summary_profile_id,
  DROP COLUMN IF EXISTS summary_enabled,
  DROP COLUMN IF EXISTS session_memory_max_input_tokens,
  DROP COLUMN IF EXISTS session_memory_relevance_limit,
  DROP COLUMN IF EXISTS session_memory_recent_window_events,
  DROP COLUMN IF EXISTS session_memory_enabled,
  DROP COLUMN IF EXISTS max_input_tokens,
  DROP COLUMN IF EXISTS max_events,
  DROP COLUMN IF EXISTS data_policy,
  DROP COLUMN IF EXISTS profile_id;
