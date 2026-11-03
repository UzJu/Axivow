-- +goose Up
-- Envelope-encrypted upstream provider credentials. Only the Backend holds the
-- KEK; the gateway fetches plaintext over the control-plane channel.
CREATE TABLE IF NOT EXISTS gateway_provider_credentials (
    provider_id text PRIMARY KEY,
    sealed      bytea       NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE IF EXISTS gateway_provider_credentials;
