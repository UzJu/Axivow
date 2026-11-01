-- +goose Up
CREATE TABLE model_daily_usage (
 profile_id text NOT NULL,
 usage_day date NOT NULL,
 reserved_tokens bigint NOT NULL DEFAULT 0 CHECK (reserved_tokens>=0),
 PRIMARY KEY(profile_id,usage_day)
);
ALTER TABLE assessment_runs ADD COLUMN request_config jsonb NOT NULL DEFAULT '{}';
ALTER TABLE assessment_runs ADD COLUMN claimed_at timestamptz;
ALTER TABLE assessment_runs ADD COLUMN attempt integer NOT NULL DEFAULT 0;
ALTER TABLE assessment_runs ADD COLUMN execution_details jsonb NOT NULL DEFAULT '{}';
INSERT INTO permissions(code) VALUES ('models:write') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions(role_id,permission_id)
SELECT r.id,p.id FROM roles r CROSS JOIN permissions p WHERE r.name='platform_admin' AND p.code='models:write' ON CONFLICT DO NOTHING;
CREATE INDEX assessment_runs_recovery_idx ON assessment_runs(claimed_at) WHERE state IN ('static_running','ai_running','sandbox_running');
-- +goose Down
DROP TABLE model_daily_usage;
ALTER TABLE assessment_runs DROP COLUMN request_config;
DROP INDEX assessment_runs_recovery_idx;
ALTER TABLE assessment_runs DROP COLUMN execution_details;
ALTER TABLE assessment_runs DROP COLUMN attempt;
ALTER TABLE assessment_runs DROP COLUMN claimed_at;
DELETE FROM permissions WHERE code='models:write';
