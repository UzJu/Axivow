-- +goose Up
ALTER TABLE runtime_judgment_settings
  ADD COLUMN async_enabled boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE runtime_judgment_settings
  DROP COLUMN async_enabled;
