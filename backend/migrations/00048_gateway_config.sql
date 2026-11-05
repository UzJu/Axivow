-- +goose Up
-- Gateway data-plane configuration: routes and providers published to the
-- gateway as a signed bundle. Single-row document keyed to one deployment.
CREATE TABLE IF NOT EXISTS gateway_config (
    id         smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    routes     jsonb    NOT NULL DEFAULT '[]'::jsonb,
    providers  jsonb    NOT NULL DEFAULT '[]'::jsonb,
    updated_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO gateway_config (id) VALUES (1) ON CONFLICT (id) DO NOTHING;
