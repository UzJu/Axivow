-- +goose Up
-- 模型地址访问控制的逐地址执行状态。与资产观测表分开：资产快照用清单语义
-- （complete=true 会删除缺失项），而出口状态是持续更新的运行状态。
CREATE TABLE model_endpoint_egress (
    organization_id uuid NOT NULL,
    endpoint_id uuid NOT NULL REFERENCES endpoints (id) ON DELETE CASCADE,
    agent_product text NOT NULL,
    address_key text NOT NULL,
    host text NOT NULL,
    port integer NOT NULL,
    policy_version text NOT NULL,
    policy_revision text NOT NULL,
    policy_source text NOT NULL,
    delivery_state text NOT NULL,
    expectation text NOT NULL,
    effective_action text NOT NULL,
    enforcement jsonb NOT NULL DEFAULT '[]'::jsonb,
    observed jsonb NOT NULL DEFAULT '{}'::jsonb,
    drift text[] NOT NULL DEFAULT '{}',
    snapshot_seq bigint NOT NULL,
    observed_at timestamptz NOT NULL,
    PRIMARY KEY (organization_id, endpoint_id, agent_product, address_key)
);

CREATE INDEX model_endpoint_egress_keys_idx
    ON model_endpoint_egress (organization_id, address_key);

-- +goose Down
DROP TABLE IF EXISTS model_endpoint_egress;
