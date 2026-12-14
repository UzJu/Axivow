-- +goose Up
-- 历史数据修复：antigravity adapter 曾把每个工作区的 .agents/.agent/_agents/
-- _agent 共享目录当作 Antigravity 资产，于是任何包含这些目录的项目都会让端点
-- 出现 Antigravity 产品（即使 Antigravity 从未安装）。这些目录是多个 Agent
-- 共用的约定，不属于 Antigravity 的产品证据。
--
-- 修复后的 adapter 不再扫描这些共享目录（共享资产改由未归属的共享工作区发现
-- 上报）。本迁移按同一归属规则回收已入库的 workspace 资产：非 prompt 资产
-- （skill/hook/plugin/mcp）回收；prompt 只回收 source_path 位于共享目录内的
-- 规则文件，workspace 根目录的 GEMINI.md/AGENTS.md 候选保留。回收后标记脏桶，
-- 由 Worker 重算汇总。未安装产品的候选由 00147 和写入路径处理。
WITH removed AS (
    UPDATE endpoint_asset_observations o
    SET state = 'removed'
    FROM assets a
    WHERE a.id = o.asset_id
      AND a.organization_id = o.organization_id
      AND o.state = 'observed'
      AND o.agent_product = 'antigravity'
      AND o.source_scope LIKE 'antigravity-project:%'
      AND (
          a.asset_type NOT IN ('agent', 'prompt')
          OR (
              a.asset_type = 'prompt'
              AND o.source_path ~* '(^|[/\\])(\.agents|\.agent|_agents|_agent)[/\\]'
          )
      )
    RETURNING o.organization_id, o.endpoint_id, o.agent_product
)
INSERT INTO inventory_rollup_dirty (organization_id, endpoint_id, agent_product)
SELECT DISTINCT organization_id, endpoint_id, agent_product FROM removed
ON CONFLICT (organization_id, endpoint_id, agent_product)
DO UPDATE SET version = inventory_rollup_dirty.version + 1, updated_at = now();

-- +goose Down
-- 数据修复不可逆：已回收的错误观测不会在回滚时恢复。
SELECT 1;
