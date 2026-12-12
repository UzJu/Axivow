-- +goose NO TRANSACTION
-- +goose Up
-- 合并前 126/128/129 在两个分支各自编号：旧分支的 126（研判索引）、128（防护
-- 开关）、129（防护回填）与 uninstall/产品版本索引占用同一版本号。重编号后，
-- 在旧分支上跑过的数据库已有 126/128/129 记录，goose 会把同名新迁移当成已应用
-- 而跳过。这里幂等地补回被跳过的 DDL，供这类升级数据库使用。
CREATE TABLE IF NOT EXISTS local_uninstall_challenges (
    installation_id text NOT NULL REFERENCES agent_installations(installation_id) ON DELETE CASCADE,
    nonce bytea NOT NULL CHECK (octet_length(nonce) = 32),
    PRIMARY KEY (installation_id, nonce)
);
ALTER TABLE control_actions ADD COLUMN IF NOT EXISTS uninstall_installation_id text;

CREATE INDEX CONCURRENTLY IF NOT EXISTS runtime_events_endpoint_product_versions_idx
    ON runtime_events (organization_id, endpoint_id, observed_at DESC, id DESC)
    WHERE source = 'agent' AND session_id IS NOT NULL AND left(native_event_name, 6) <> 'Axivow' AND product_version <> '';
CREATE INDEX CONCURRENTLY IF NOT EXISTS runtime_events_endpoint_agent_activity_idx
    ON runtime_events (organization_id, endpoint_id, agent_product, observed_at DESC, id DESC)
    WHERE source = 'agent' AND session_id IS NOT NULL AND left(native_event_name, 6) <> 'Axivow';

-- +goose Down
-- 与 128_uninstall_89_compatibility 相同：这些对象可能由其他迁移创建，回滚保留。
SELECT 1;
