-- +goose Up
ALTER TABLE control_actions ADD COLUMN parameters jsonb NOT NULL DEFAULT '{}'::jsonb;
-- +goose Down
ALTER TABLE control_actions DROP COLUMN parameters;
