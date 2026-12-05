-- +goose Up
-- Key/upstream dimensions for usage filters. Rows written before this migration
-- keep empty values; the console treats empty as "unattributed".
ALTER TABLE gateway_traces ADD COLUMN IF NOT EXISTS key_id text NOT NULL DEFAULT '';
ALTER TABLE gateway_traces ADD COLUMN IF NOT EXISTS provider text NOT NULL DEFAULT '';
ALTER TABLE gateway_traces ADD COLUMN IF NOT EXISTS route_id text NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS gateway_traces_org_key_idx
    ON gateway_traces (organization_id, key_id, started_at DESC);
CREATE INDEX IF NOT EXISTS gateway_traces_org_provider_idx
    ON gateway_traces (organization_id, provider, started_at DESC);

-- +goose Down
DROP INDEX IF EXISTS gateway_traces_org_provider_idx;
DROP INDEX IF EXISTS gateway_traces_org_key_idx;
ALTER TABLE gateway_traces DROP COLUMN IF EXISTS route_id;
ALTER TABLE gateway_traces DROP COLUMN IF EXISTS provider;
ALTER TABLE gateway_traces DROP COLUMN IF EXISTS key_id;
