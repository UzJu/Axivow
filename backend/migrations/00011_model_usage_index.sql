-- +goose Up
-- +goose StatementBegin
-- 模型视角的终端下钻按 (asset, last_seen) 排序并分页；观测表当前只有
-- asset_id 单列索引，终端数量增长后排序会退化。该索引同时覆盖组织与资产，
-- 让单模型的上万条观测按最近时间读取。
CREATE INDEX IF NOT EXISTS endpoint_asset_obs_org_asset_seen_idx
    ON endpoint_asset_observations (organization_id, asset_id, last_seen_at DESC, id DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS endpoint_asset_obs_org_asset_seen_idx;
-- +goose StatementEnd
