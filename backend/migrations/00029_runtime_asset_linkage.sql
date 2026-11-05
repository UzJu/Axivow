-- +goose Up
-- 运行时事件与告警的稳定资产关联。关联是可选证据，不是资产存在性的前提：
-- 历史行不回填，NULL 表示“未知/未关联”，不得当作“该资产没有运行时风险”。
-- asset_link_source 取 agent | backend | ambiguous | none；空串表示迁移前的
-- 历史行，由读取时的推断来源补充。
ALTER TABLE runtime_events
    ADD COLUMN IF NOT EXISTS asset_id uuid REFERENCES assets(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS asset_version_id uuid REFERENCES asset_versions(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS asset_link_source text NOT NULL DEFAULT '';

ALTER TABLE runtime_alerts
    ADD COLUMN IF NOT EXISTS asset_id uuid REFERENCES assets(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS asset_version_id uuid REFERENCES asset_versions(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS asset_link_source text NOT NULL DEFAULT '';

-- 资产读路径按资产聚合事件与告警。
CREATE INDEX IF NOT EXISTS runtime_events_org_asset_observed_idx
    ON runtime_events (organization_id, asset_id, observed_at DESC);
CREATE INDEX IF NOT EXISTS runtime_alerts_org_asset_last_seen_idx
    ON runtime_alerts (organization_id, asset_id, last_seen DESC);

-- 告警按会话反查：内部 runtime session UUID 是首选键；历史/未关联告警回退
-- 到原生 session id + endpoint 组合。
CREATE INDEX IF NOT EXISTS runtime_alerts_org_runtime_session_idx
    ON runtime_alerts (organization_id, (scope->>'runtime_session_id'));
CREATE INDEX IF NOT EXISTS runtime_alerts_org_session_endpoint_idx
    ON runtime_alerts (organization_id, (scope->>'session_id'), (scope->>'endpoint_id'));

-- +goose Down
DROP INDEX IF EXISTS runtime_alerts_org_session_endpoint_idx;
DROP INDEX IF EXISTS runtime_alerts_org_runtime_session_idx;
DROP INDEX IF EXISTS runtime_alerts_org_asset_last_seen_idx;
DROP INDEX IF EXISTS runtime_events_org_asset_observed_idx;

ALTER TABLE runtime_alerts
    DROP COLUMN IF EXISTS asset_link_source,
    DROP COLUMN IF EXISTS asset_version_id,
    DROP COLUMN IF EXISTS asset_id;

ALTER TABLE runtime_events
    DROP COLUMN IF EXISTS asset_link_source,
    DROP COLUMN IF EXISTS asset_version_id,
    DROP COLUMN IF EXISTS asset_id;
