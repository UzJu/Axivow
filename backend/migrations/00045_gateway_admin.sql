-- +goose Up
CREATE TABLE IF NOT EXISTS gateway_keys (
    key_id         text PRIMARY KEY,
    tenant_id      text NOT NULL,
    app_id         text NOT NULL,
    secret_hash    text NOT NULL,
    allowed_models jsonb NOT NULL DEFAULT '[]',
    disabled       boolean NOT NULL DEFAULT false,
    expires_at     timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS gateway_policy_revisions (
    id         bigserial PRIMARY KEY,
    version    text NOT NULL,
    raw        bytea NOT NULL,
    signature  bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS gateway_audit (
    event_id    text PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    decision    text NOT NULL,
    payload     jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS gateway_audit_time_idx ON gateway_audit (occurred_at DESC);
