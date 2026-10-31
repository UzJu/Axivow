-- +goose Up
-- One row per discovery scope (user home or project root) per product. Scopes
-- are reported even when they contain no assets, so the console can separate
-- "checked and empty" from "not checked".
CREATE TABLE endpoint_discovery_scopes (
    organization_id uuid NOT NULL,
    endpoint_id uuid NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    agent_product text NOT NULL DEFAULT '',
    scope_key text NOT NULL,
    kind text NOT NULL DEFAULT '',
    path text NOT NULL DEFAULT '',
    complete boolean NOT NULL DEFAULT false,
    asset_count bigint NOT NULL DEFAULT 0,
    reason text NOT NULL DEFAULT '',
    observed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (endpoint_id, agent_product, scope_key)
);

CREATE INDEX endpoint_discovery_scopes_org_idx
    ON endpoint_discovery_scopes (organization_id, endpoint_id, agent_product);

-- +goose Down
DROP TABLE IF EXISTS endpoint_discovery_scopes;
