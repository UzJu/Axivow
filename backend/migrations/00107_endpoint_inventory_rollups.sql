-- +goose Up
-- +goose StatementBegin
-- 端点资产汇总读模型：按 (organization_id, endpoint_id, agent_product) 预聚合
-- endpoint_asset_observations，避免资产页/端点抽屉每次请求都扫描明细做
-- COUNT(DISTINCT)/GROUP BY/版本取最新。
--
-- 口径与读侧旧查询一致：
--   * asset_count：该桶内 state='observed' 且 permission_state 为 observed 或
--     空串的去重资产数（成功识别）。
--   * coverage_count：该桶内 state='observed' 且 permission_state 非空且非
--     observed 的观测行数（当前覆盖缺口）。
--   * product_version / adapter_version：只取 asset_type='agent'、成功识别且
--     字段非空的观测中 last_seen_at 最新（同时间按 id DESC）的值。
--   * assets_by_type：{"positive": {asset_type: [asset_id...]},
--     "coverage": {asset_type: [asset_id...]}}，只含上述两类当前观测，
--     供组织级去重统计（同一资产可能出现在多个端点/产品桶）。
CREATE TABLE endpoint_inventory_rollups (
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    endpoint_id     uuid        NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    agent_product   text        NOT NULL,
    asset_count     bigint      NOT NULL DEFAULT 0,
    coverage_count  bigint      NOT NULL DEFAULT 0,
    product_version text        NOT NULL DEFAULT '',
    adapter_version text        NOT NULL DEFAULT '',
    assets_by_type  jsonb       NOT NULL DEFAULT '{"positive":{},"coverage":{}}'::jsonb,
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, endpoint_id, agent_product)
);

-- 组织级产品统计（observedAgentProducts / OrgInventoryStats）按组织+产品过滤。
CREATE INDEX IF NOT EXISTS endpoint_inventory_rollups_org_product_idx
    ON endpoint_inventory_rollups (organization_id, agent_product);

-- 重算并 upsert 一个桶。写入路径与迁移回填共用这一个函数，保证「汇总等于
-- 明细」只有一份口径实现。
--
-- 并发正确性：先确保桶行存在，再对该行 FOR UPDATE。同一桶的并发写入据此
-- 串行；后获得锁的事务在 READ COMMITTED 下用新语句快照重算，能看到先前
-- 所有已提交观测，因此最终汇总收敛到明细。函数只在桶内存在观测时写入，
-- 不会凭空创建没有明细的产品行。
CREATE OR REPLACE FUNCTION endpoint_inventory_rollup_sync(
    p_organization_id uuid,
    p_endpoint_id uuid,
    p_agent_product text
) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM endpoint_asset_observations
        WHERE organization_id = p_organization_id
          AND endpoint_id = p_endpoint_id
          AND agent_product = p_agent_product
    ) THEN
        RETURN;
    END IF;

    INSERT INTO endpoint_inventory_rollups (organization_id, endpoint_id, agent_product)
    VALUES (p_organization_id, p_endpoint_id, p_agent_product)
    ON CONFLICT (organization_id, endpoint_id, agent_product) DO NOTHING;

    PERFORM 1 FROM endpoint_inventory_rollups
    WHERE organization_id = p_organization_id
      AND endpoint_id = p_endpoint_id
      AND agent_product = p_agent_product
    FOR UPDATE;

    WITH obs AS (
        SELECT
            o.asset_id,
            o.metadata,
            o.last_seen_at,
            o.id,
            a.asset_type,
            (o.state = 'observed'
                AND (o.permission_state = 'observed' OR o.permission_state = '')) AS positive,
            (o.state = 'observed'
                AND o.permission_state <> 'observed'
                AND o.permission_state <> '') AS coverage
        FROM endpoint_asset_observations o
        JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
        WHERE o.organization_id = p_organization_id
          AND o.endpoint_id = p_endpoint_id
          AND o.agent_product = p_agent_product
    ),
    totals AS (
        SELECT
            COUNT(DISTINCT asset_id) FILTER (WHERE positive) AS asset_count,
            COUNT(*) FILTER (WHERE coverage) AS coverage_count,
            COALESCE((
                array_agg(metadata ->> 'product_version' ORDER BY last_seen_at DESC, id DESC)
                FILTER (WHERE asset_type = 'agent' AND positive
                          AND COALESCE(metadata ->> 'product_version', '') <> '')
            )[1], '') AS product_version,
            COALESCE((
                array_agg(metadata ->> 'adapter_version' ORDER BY last_seen_at DESC, id DESC)
                FILTER (WHERE asset_type = 'agent' AND positive
                          AND COALESCE(metadata ->> 'adapter_version', '') <> '')
            )[1], '') AS adapter_version
        FROM obs
    ),
    type_arrays AS (
        SELECT asset_type, positive, jsonb_agg(DISTINCT asset_id) AS ids
        FROM obs
        WHERE positive OR coverage
        GROUP BY asset_type, positive
    ),
    by_type AS (
        SELECT jsonb_build_object(
            'positive', COALESCE(
                jsonb_object_agg(asset_type, ids) FILTER (WHERE positive), '{}'::jsonb),
            'coverage', COALESCE(
                jsonb_object_agg(asset_type, ids) FILTER (WHERE NOT positive), '{}'::jsonb)
        ) AS value
        FROM type_arrays
    )
    INSERT INTO endpoint_inventory_rollups (
        organization_id, endpoint_id, agent_product,
        asset_count, coverage_count, product_version, adapter_version,
        assets_by_type, updated_at
    )
    SELECT
        p_organization_id, p_endpoint_id, p_agent_product,
        t.asset_count, t.coverage_count, t.product_version, t.adapter_version,
        by_type.value,
        now()
    FROM totals t
    CROSS JOIN by_type
    ON CONFLICT (organization_id, endpoint_id, agent_product) DO UPDATE SET
        asset_count = EXCLUDED.asset_count,
        coverage_count = EXCLUDED.coverage_count,
        product_version = EXCLUDED.product_version,
        adapter_version = EXCLUDED.adapter_version,
        assets_by_type = EXCLUDED.assets_by_type,
        updated_at = EXCLUDED.updated_at;
END;
$$;

-- 从现有明细回填。每个 (organization_id, endpoint_id, agent_product) 桶调用
-- 同一个重算函数，确保回填结果与之后写入维护的结果完全一致。
SELECT endpoint_inventory_rollup_sync(organization_id, endpoint_id, agent_product)
FROM (
    SELECT DISTINCT organization_id, endpoint_id, agent_product
    FROM endpoint_asset_observations
) buckets;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP FUNCTION IF EXISTS endpoint_inventory_rollup_sync(uuid, uuid, text);
DROP TABLE IF EXISTS endpoint_inventory_rollups;
-- +goose StatementEnd
