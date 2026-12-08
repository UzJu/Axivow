-- +goose Up
-- Address detail pages one host:port authority and aggregates across all of
-- its terminals. Without this index the query scans every egress row in the
-- organization, which degrades with large terminal fleets.
CREATE INDEX model_endpoint_egress_authority_idx
    ON model_endpoint_egress (organization_id, host, port, agent_product, observed_at DESC);

-- +goose Down
DROP INDEX IF EXISTS model_endpoint_egress_authority_idx;
