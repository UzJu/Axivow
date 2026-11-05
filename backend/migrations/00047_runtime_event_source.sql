-- +goose Up
ALTER TABLE runtime_events ADD COLUMN IF NOT EXISTS source text NOT NULL DEFAULT 'agent';
ALTER TABLE runtime_events ALTER COLUMN endpoint_id DROP NOT NULL;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'runtime_events_source_endpoint_check'
    ) THEN
        ALTER TABLE runtime_events ADD CONSTRAINT runtime_events_source_endpoint_check
            CHECK ((source = 'agent' AND endpoint_id IS NOT NULL) OR source = 'gateway');
    END IF;
END $$;
-- +goose StatementEnd

CREATE UNIQUE INDEX IF NOT EXISTS runtime_events_source_event_idx
    ON runtime_events (organization_id, source, event_id);
