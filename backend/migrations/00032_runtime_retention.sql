-- +goose Up
-- +goose StatementBegin
ALTER TABLE runtime_events ADD COLUMN retention_until timestamptz NOT NULL DEFAULT (now() + interval '90 days');
ALTER TABLE runtime_alerts ADD COLUMN retention_until timestamptz NOT NULL DEFAULT (now() + interval '90 days');
ALTER TABLE runtime_judgments ADD COLUMN retention_until timestamptz NOT NULL DEFAULT (now() + interval '90 days');
CREATE INDEX runtime_events_retention_idx ON runtime_events (retention_until);
CREATE INDEX runtime_alerts_retention_idx ON runtime_alerts (retention_until);
CREATE INDEX runtime_judgments_retention_idx ON runtime_judgments (retention_until);
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS runtime_judgments_retention_idx;
DROP INDEX IF EXISTS runtime_alerts_retention_idx;
DROP INDEX IF EXISTS runtime_events_retention_idx;
ALTER TABLE runtime_judgments DROP COLUMN IF EXISTS retention_until;
ALTER TABLE runtime_alerts DROP COLUMN IF EXISTS retention_until;
ALTER TABLE runtime_events DROP COLUMN IF EXISTS retention_until;
