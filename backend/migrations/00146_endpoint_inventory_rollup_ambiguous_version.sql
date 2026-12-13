-- +goose Up
-- +goose StatementBegin
-- 恢复“版本歧义 → 空串”的汇总口径。00107 的注释自称与读侧旧查询一致，
-- 但旧查询（commit 3761ede9 之后）在多个安装版本并存时返回空串，由前端
-- 回退到逐安装路径的版本列表；00107 却取了最新值。这里重定义函数并回填。
--
-- 规则：桶内成功识别的 agent 安装（install_evidence 非 false、无
-- install_version_conflict）只上报一个不同版本时给出该值，否则为空串。
-- adapter_version 仍取最新非空值。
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
                SELECT CASE
                    WHEN COUNT(DISTINCT metadata ->> 'product_version') = 1
                        THEN MIN(metadata ->> 'product_version')
                    ELSE ''
                END
                FROM obs
                WHERE asset_type = 'agent' AND positive
                  AND COALESCE(metadata ->> 'install_evidence', 'true') <> 'false'
                  AND COALESCE(metadata ->> 'install_version_conflict', 'false') <> 'true'
                  AND COALESCE(metadata ->> 'product_version', '') <> ''
            ), '') AS product_version,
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

SELECT endpoint_inventory_rollup_sync(organization_id, endpoint_id, agent_product)
FROM (
    SELECT DISTINCT organization_id, endpoint_id, agent_product
    FROM endpoint_asset_observations
) buckets;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- 回退到 00107 的“最新非空版本”口径。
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

SELECT endpoint_inventory_rollup_sync(organization_id, endpoint_id, agent_product)
FROM (
    SELECT DISTINCT organization_id, endpoint_id, agent_product
    FROM endpoint_asset_observations
) buckets;
-- +goose StatementEnd
