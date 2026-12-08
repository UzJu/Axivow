-- +goose NO TRANSACTION
-- +goose Up
-- Drop a potentially invalid index from an interrupted prior attempt before retrying.
DROP INDEX CONCURRENTLY IF EXISTS runtime_events_endpoint_product_versions_idx;
CREATE INDEX CONCURRENTLY runtime_events_endpoint_product_versions_idx
    ON runtime_events (organization_id, endpoint_id, observed_at DESC, id DESC)
    WHERE source = 'agent' AND session_id IS NOT NULL AND left(native_event_name, 6) <> 'Axivow' AND product_version <> '';
DROP INDEX CONCURRENTLY IF EXISTS runtime_events_endpoint_agent_activity_idx;
CREATE INDEX CONCURRENTLY runtime_events_endpoint_agent_activity_idx
    ON runtime_events (organization_id, endpoint_id, agent_product, observed_at DESC, id DESC)
    WHERE source = 'agent' AND session_id IS NOT NULL AND left(native_event_name, 6) <> 'Axivow';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS runtime_events_endpoint_agent_activity_idx;
DROP INDEX CONCURRENTLY IF EXISTS runtime_events_endpoint_product_versions_idx;
