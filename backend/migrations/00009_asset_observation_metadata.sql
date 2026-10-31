-- +goose Up
-- +goose StatementBegin
-- 端点观测保留 Agent 上报的元数据（安装路径、版本、插件组件、MCP transport 等）。
-- 只存已脱敏的键值；凭证值由 Agent 侧过滤。
ALTER TABLE endpoint_asset_observations
    ADD COLUMN IF NOT EXISTS metadata jsonb NOT NULL DEFAULT '{}'::jsonb;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE endpoint_asset_observations DROP COLUMN IF EXISTS metadata;
-- +goose StatementEnd
