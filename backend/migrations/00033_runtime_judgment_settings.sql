-- +goose Up
-- +goose StatementBegin
CREATE TABLE runtime_judgment_settings (
    organization_id uuid PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    enabled boolean NOT NULL DEFAULT false,
    events text[] NOT NULL DEFAULT ARRAY['UserPromptSubmit','PreToolUse','PermissionRequest'],
    timeout_ms integer NOT NULL DEFAULT 2500,
    min_confidence double precision NOT NULL DEFAULT 0.8,
    failure_mode text NOT NULL DEFAULT 'observe',
    risk_block_threshold double precision NOT NULL DEFAULT 0,
    canary_percent integer NOT NULL DEFAULT 100,
    shadow boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (timeout_ms BETWEEN 100 AND 180000),
    CHECK (min_confidence BETWEEN 0 AND 1),
    CHECK (failure_mode IN ('observe','closed')),
    CHECK (risk_block_threshold BETWEEN 0 AND 100),
    CHECK (canary_percent BETWEEN 0 AND 100)
);
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS runtime_judgment_settings;
