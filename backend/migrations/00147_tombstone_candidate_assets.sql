-- +goose Up
-- 历史数据修复：旧版 Agent 会把工作区里的静态候选文件（candidate=true,
-- loaded=false，例如未被 Antigravity 加载的 GEMINI.md / AGENTS.md）作为普通
-- 资产上报，而当时的写入路径只要看到该产品的任意 Agent 占位项就视为产品存在，
-- 于是为从未安装的产品写入了这些候选文件。
--
-- 新写入路径已按“安装证据”过滤（见 transport/agentgrpc handleAssetSnapshot）：
-- not_found 占位不是安装证据，只有 observed / 空 / permission_denied /
-- unsupported 的 Agent 观测才算。本迁移用同一判定一次性回收已经入库的错误观测，
-- 并标记脏桶由 Worker 重算汇总。已安装产品的候选文件不受影响。
WITH misattributed AS (
    SELECT o.organization_id, o.endpoint_id, o.agent_product
    FROM endpoint_asset_observations o
    JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
    WHERE o.state = 'observed'
      AND o.agent_product <> ''
      AND a.asset_type <> 'agent'
      AND o.metadata ->> 'candidate' = 'true'
      AND o.metadata ->> 'loaded' = 'false'
      AND NOT EXISTS (
          SELECT 1
          FROM endpoint_asset_observations i
          JOIN assets ia ON ia.id = i.asset_id AND ia.organization_id = i.organization_id
          WHERE i.organization_id = o.organization_id
            AND i.endpoint_id = o.endpoint_id
            AND i.agent_product = o.agent_product
            AND i.state = 'observed'
            AND ia.asset_type = 'agent'
            AND (
                i.permission_state = 'observed'
                OR i.permission_state = ''
                OR i.permission_state = 'permission_denied'
                OR i.permission_state = 'unsupported'
            )
      )
),
removed AS (
    UPDATE endpoint_asset_observations o
    SET state = 'removed'
    FROM assets a, misattributed m
    WHERE a.id = o.asset_id
      AND a.organization_id = o.organization_id
      AND o.organization_id = m.organization_id
      AND o.endpoint_id = m.endpoint_id
      AND o.agent_product = m.agent_product
      AND o.state = 'observed'
      AND a.asset_type <> 'agent'
      AND o.metadata ->> 'candidate' = 'true'
      AND o.metadata ->> 'loaded' = 'false'
    RETURNING o.organization_id, o.endpoint_id, o.agent_product
)
INSERT INTO inventory_rollup_dirty (organization_id, endpoint_id, agent_product)
SELECT DISTINCT organization_id, endpoint_id, agent_product FROM removed
ON CONFLICT (organization_id, endpoint_id, agent_product)
DO UPDATE SET version = inventory_rollup_dirty.version + 1, updated_at = now();

-- +goose Down
-- 数据修复不可逆：已回收的错误观测不会在回滚时恢复。
SELECT 1;
