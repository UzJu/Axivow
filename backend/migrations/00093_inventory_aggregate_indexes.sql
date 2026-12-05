-- +goose Up
-- +goose StatementBegin
-- 终端/资产聚合页的索引。查询形态：终端清单按 organization_id 过滤、id 键集
-- 分页；部门与状态筛选；产品页按 (organization_id, agent_product) 聚合整组织
-- 的观测；资产页按 id 键集分页。

-- 终端清单/部门筛选/状态统计。复合索引把过滤列放在 id 前，让过滤后的键集
-- 分页仍按 id 顺序读取，而不是扫描整组织再排序。
CREATE INDEX IF NOT EXISTS endpoints_org_id_idx
    ON endpoints (organization_id, id);
CREATE INDEX IF NOT EXISTS endpoints_org_status_id_idx
    ON endpoints (organization_id, status, id);
CREATE INDEX IF NOT EXISTS endpoints_org_group_id_idx
    ON endpoints (organization_id, group_id, id);

-- 清单行取最近一次安装记录（endpointSelect 的 LATERAL）。原索引只有
-- endpoint_id，逐个终端还要排序 created_at。
CREATE INDEX IF NOT EXISTS agent_installations_endpoint_created_idx
    ON agent_installations (endpoint_id, created_at DESC);

-- 产品聚合（ListProductSummaries/CountProductSummaries/fillProductDetails/
-- observedAgentProducts）按组织与产品扫描观测。INCLUDE 让计数查询可走
-- index-only scan，避免回表读取 endpoint_id/asset_id/permission_state。
CREATE INDEX IF NOT EXISTS endpoint_asset_obs_org_product_state_idx
    ON endpoint_asset_observations (organization_id, agent_product, state)
    INCLUDE (asset_id, endpoint_id, permission_state);

-- 资产清单与未归属组件按 id 键集分页，避免跨组织随机扫描主键索引。
CREATE INDEX IF NOT EXISTS assets_org_id_idx
    ON assets (organization_id, id);

-- 上传的 Skill 内容按 content_hash 回填资产版本（FindAssetVersionByHash）。
CREATE INDEX IF NOT EXISTS asset_versions_org_content_created_idx
    ON asset_versions (organization_id, content_hash, created_at DESC);

-- 资产关系的反向查找（src 由主键前缀覆盖，dst 原先没有索引）。
CREATE INDEX IF NOT EXISTS asset_relationships_dst_idx
    ON asset_relationships (dst_asset_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS asset_relationships_dst_idx;
DROP INDEX IF EXISTS asset_versions_org_content_created_idx;
DROP INDEX IF EXISTS assets_org_id_idx;
DROP INDEX IF EXISTS endpoint_asset_obs_org_product_state_idx;
DROP INDEX IF EXISTS agent_installations_endpoint_created_idx;
DROP INDEX IF EXISTS endpoints_org_group_id_idx;
DROP INDEX IF EXISTS endpoints_org_status_id_idx;
DROP INDEX IF EXISTS endpoints_org_id_idx;
-- +goose StatementEnd
