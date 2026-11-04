-- +goose Up
ALTER TABLE gateway_traces ADD COLUMN IF NOT EXISTS findings jsonb NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE gateway_traces DROP COLUMN IF EXISTS findings;
