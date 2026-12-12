-- +goose Up
ALTER TABLE sandbox_runs
  ADD COLUMN exit_code integer,
  ADD COLUMN log_summary text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sandbox_runs
  DROP COLUMN log_summary,
  DROP COLUMN exit_code;
