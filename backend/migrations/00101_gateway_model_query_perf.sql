-- +goose Up
-- +goose StatementBegin
-- 模型用量聚合与 Gateway 保留清理的索引补强。
--
-- endpoint_asset_observations 目前只有 asset_id 与 (endpoint_id, source_scope,
-- source_key) 索引，模型用量聚合按 organization_id 过滤并与 assets 按
-- (organization_id, asset_id) 关联。00093 的
-- endpoint_asset_obs_org_product_state_idx 已覆盖按 agent_product 的聚合，
-- 这里只补按资产关联的租户前缀，避免重复索引。
CREATE INDEX IF NOT EXISTS endpoint_asset_obs_org_asset_idx
    ON endpoint_asset_observations (organization_id, asset_id);

-- Gateway trace 正文保留清理按 (organization_id, created_at) 分批删除；
-- 既有 created_at 单列索引无法先按租户收窄。
CREATE INDEX IF NOT EXISTS gateway_trace_content_org_created_idx
    ON gateway_trace_content (organization_id, created_at);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS gateway_trace_content_org_created_idx;
DROP INDEX IF EXISTS endpoint_asset_obs_org_asset_idx;
-- +goose StatementEnd
