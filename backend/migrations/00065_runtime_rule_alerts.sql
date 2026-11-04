-- +goose Up
ALTER TABLE runtime_judgment_settings
    ADD COLUMN IF NOT EXISTS rule_alerts_enabled boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE runtime_judgment_settings DROP COLUMN IF EXISTS rule_alerts_enabled;
