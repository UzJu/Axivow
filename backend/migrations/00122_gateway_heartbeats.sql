-- +goose Up
-- Gateway data-plane instance liveness. One row per gateway instance, updated
-- on every heartbeat; stale rows are pruned by the recorder.
CREATE TABLE IF NOT EXISTS gateway_heartbeats (
    organization_id uuid NOT NULL,
    instance_id     text NOT NULL,
    version         text NOT NULL DEFAULT '',
    started_at      timestamptz NOT NULL,
    reported_at     timestamptz NOT NULL,
    PRIMARY KEY (organization_id, instance_id)
);

CREATE INDEX IF NOT EXISTS gateway_heartbeats_reported_idx
    ON gateway_heartbeats (organization_id, reported_at DESC);

-- +goose Down
DROP TABLE IF EXISTS gateway_heartbeats;
