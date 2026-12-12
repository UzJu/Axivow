-- +goose Up
-- 资产快照写入与汇总投影之间的脏队列：写入方只标记 (endpoint, product)，
-- 由 Worker 用 FOR UPDATE SKIP LOCKED 领取并异步重算 endpoint_inventory_rollups。
-- version 是栅栏：投影期间被再次标记的行版本号变化，不会被旧投影删除。
CREATE TABLE inventory_rollup_dirty (
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    endpoint_id     uuid        NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    agent_product   text        NOT NULL,
    version         bigint      NOT NULL DEFAULT 1,
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, endpoint_id, agent_product)
);

CREATE INDEX IF NOT EXISTS inventory_rollup_dirty_updated_idx
    ON inventory_rollup_dirty (updated_at);

-- +goose Down
DROP TABLE IF EXISTS inventory_rollup_dirty;
