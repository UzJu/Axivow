-- +goose Up
-- 历史数据修复：antigravity adapter 曾把每个工作区的 .agents/.agent/_agents/
-- _agent 共享目录当作 Antigravity 资产，于是任何包含这些目录的项目都会让端点
-- 出现 Antigravity 产品（即使 Antigravity 从未安装）。这些目录是多个 Agent
-- 共用的约定，不属于 Antigravity 的产品证据。
--
-- 修复后的 adapter 不再扫描这些共享目录。本迁移按同一个归属规则回收已入库的
-- workspace 非 prompt 资产（skill/rule/hook/plugin/mcp），并标记脏桶由 Worker
-- 重算汇总。workspace 的 GEMINI.md/AGENTS.md 是候选指令文件，保留原状；未安装
-- 产品的候选由 00147 和写入路径处理。
WITH misattributed AS (
    SELECT o.organization_id, o.endpoint_id, o.agent_product
    FROM endpoint_asset_observations o
    JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
    WHERE o.state = 'observed'
      AND o.agent_product = 'antigravity'
      AND o.source_scope LIKE 'antigravity-project:%'
      AND a.asset_type NOT IN ('agent', 'prompt')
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
      AND o.source_scope LIKE 'antigravity-project:%'
      AND a.asset_type NOT IN ('agent', 'prompt')
    RETURNING o.organization_id, o.endpoint_id, o.agent_product
)
INSERT INTO inventory_rollup_dirty (organization_id, endpoint_id, agent_product)
SELECT DISTINCT organization_id, endpoint_id, agent_product FROM removed
ON CONFLICT (organization_id, endpoint_id, agent_product)
DO UPDATE SET version = inventory_rollup_dirty.version + 1, updated_at = now();

-- +goose Down
-- 数据修复不可逆：已回收的错误观测不会在回滚时恢复。
SELECT 1;
