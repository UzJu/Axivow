-- +goose Up
-- +goose StatementBegin
-- Agent 产品归属从 observations.metadata.agent_product 提升为独立列：
-- 观测唯一键必须包含产品，否则同一端点上的 Claude Code 与 Codex 会在相同
-- (source_scope, source_key) 上互相覆盖；完整快照的墓碑也必须能按产品隔离。
ALTER TABLE endpoint_asset_observations
    ADD COLUMN IF NOT EXISTS agent_product text NOT NULL DEFAULT '';

UPDATE endpoint_asset_observations
SET agent_product = metadata->>'agent_product'
WHERE agent_product = ''
  AND metadata ? 'agent_product'
  AND COALESCE(metadata->>'agent_product', '') <> '';

-- 旧的 UNIQUE (endpoint_id, source_scope, source_key) 如由 PostgreSQL 自动
-- 命名，标识符可能因超过 63 字节被截断/加哈希，不能写死名字。这里从系统
-- 目录找出恰好覆盖这三列的唯一约束并删除；没有则跳过。
DO $$
DECLARE
    con record;
BEGIN
    FOR con IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'endpoint_asset_observations'::regclass
          AND c.contype = 'u'
          AND (
              SELECT array_agg(a.attname::text ORDER BY k.ord)
              FROM unnest(c.conkey) WITH ORDINALITY AS k(attnum, ord)
              JOIN pg_attribute a
                ON a.attrelid = c.conrelid AND a.attnum = k.attnum
          ) = ARRAY['endpoint_id', 'source_scope', 'source_key']
    LOOP
        EXECUTE format('ALTER TABLE endpoint_asset_observations DROP CONSTRAINT %I', con.conname);
    END LOOP;
END;
$$;

-- 兼容用已知名称创建的实例；IF EXISTS 保证迁移可重复执行到该语句。
ALTER TABLE endpoint_asset_observations
    DROP CONSTRAINT IF EXISTS endpoint_asset_observations_endpoint_id_source_scope_source_key_key;

ALTER TABLE endpoint_asset_observations
    ADD CONSTRAINT endpoint_asset_observations_product_scope_key_key
    UNIQUE (endpoint_id, agent_product, source_scope, source_key);

-- 按产品读取观测（EndpointAssets/EndpointCoverage/ObservedScopes）与墓碑。
CREATE INDEX IF NOT EXISTS endpoint_asset_obs_org_endpoint_product_state_idx
    ON endpoint_asset_observations (organization_id, endpoint_id, agent_product, state);

-- 组织级资产的当前归属产品。历史资产无法可靠推断，回填留空。
ALTER TABLE assets
    ADD COLUMN IF NOT EXISTS agent_product text NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE assets DROP COLUMN IF EXISTS agent_product;

ALTER TABLE endpoint_asset_observations
    DROP CONSTRAINT IF EXISTS endpoint_asset_observations_product_scope_key_key;

DROP INDEX IF EXISTS endpoint_asset_obs_org_endpoint_product_state_idx;

-- 只有数据中不存在跨产品重复的 (endpoint, scope, key) 时才能恢复旧唯一键；
-- 否则回滚会失败，此时需先人工合并/清理重复观测。
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM endpoint_asset_observations
        GROUP BY endpoint_id, source_scope, source_key
        HAVING count(*) > 1
    ) THEN
        ALTER TABLE endpoint_asset_observations
            ADD CONSTRAINT endpoint_asset_observations_endpoint_id_source_scope_source_key_key
            UNIQUE (endpoint_id, source_scope, source_key);
    END IF;
END;
$$;

ALTER TABLE endpoint_asset_observations DROP COLUMN IF EXISTS agent_product;
-- +goose StatementEnd
