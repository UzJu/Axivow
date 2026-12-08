-- +goose Up
-- +goose StatementBegin
-- OS 探针证据（native_event_name='AxivowOSProbe'）是高基数的点位观察，历史
-- 数据占 runtime_events 的绝大部分行。它只用于端点抽屉展示最近 OS 证据，
-- 不应让端点/会话查询扫描数百万探针行，因此拆到独立的有界表：
--   * 摄入时按 (endpoint_id, agent_product) 只保留最近 N 条（Go 侧裁剪）；
--   * 表内按端点读取最新记录走索引；
--   * 保留期限沿用 runtime_events 的 retention_until 口径，摄入裁剪时一并清理。
-- 迁移本身只做非破坏性操作：建表/建索引，并把现有探针行中每个端点最新的
-- 200 条幂等回填；不删除、不修改 runtime_events 中的任何历史行。
CREATE TABLE IF NOT EXISTS endpoint_probe_events (
    id                   uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id      uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    installation_id      text        NOT NULL,
    endpoint_id          uuid        NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    event_id             text        NOT NULL,
    sequence             bigint      NOT NULL,
    agent_product        text        NOT NULL DEFAULT '',
    product_version      text        NOT NULL DEFAULT '',
    adapter_version      text        NOT NULL DEFAULT '',
    surface              text        NOT NULL,
    native_event_name    text        NOT NULL,
    native_schema_version text       NOT NULL DEFAULT '',
    session_run_id       text        NOT NULL DEFAULT '',
    native_agent_id      text        NOT NULL DEFAULT '',
    native_tool_id       text        NOT NULL DEFAULT '',
    field_coverage       jsonb,
    normalized_fields    jsonb,
    native_payload_json  jsonb,
    observed_at          timestamptz NOT NULL DEFAULT now(),
    asset_id             uuid,
    asset_version_id     uuid,
    asset_link_source    text        NOT NULL DEFAULT '',
    retention_until      timestamptz NOT NULL DEFAULT (now() + interval '90 days'),
    created_at           timestamptz NOT NULL DEFAULT now()
);

-- 事件幂等键：同一安装的同一 event_id 只写入一次（与 runtime_events 语义一致）。
CREATE UNIQUE INDEX IF NOT EXISTS endpoint_probe_events_installation_event_idx
    ON endpoint_probe_events (organization_id, installation_id, event_id);

-- 端点抽屉读取：按租户 + 端点取最新记录，排序键完全下推到索引。
CREATE INDEX IF NOT EXISTS endpoint_probe_events_read_idx
    ON endpoint_probe_events (organization_id, endpoint_id, observed_at DESC, id DESC);

-- 摄入裁剪：按 (租户, 端点, 产品) 分组保留最近 N 条。
CREATE INDEX IF NOT EXISTS endpoint_probe_events_prune_idx
    ON endpoint_probe_events (organization_id, endpoint_id, agent_product, observed_at DESC);
-- +goose StatementEnd

-- +goose StatementBegin
-- 一次性回填：每个 (organization_id, endpoint_id, agent_product) 取最新 200 条。
-- 只 INSERT ... ON CONFLICT DO NOTHING，重复执行幂等；现有探针约 6.5M 行，
-- 窗口排序会读全量探针行（开发库实测约 3s），只落库 16 端点 × 200 条。
INSERT INTO endpoint_probe_events
    (id, organization_id, installation_id, endpoint_id, event_id, sequence,
     agent_product, product_version, adapter_version, surface, native_event_name,
     native_schema_version, session_run_id, native_agent_id, native_tool_id,
     field_coverage, normalized_fields, native_payload_json, observed_at,
     asset_id, asset_version_id, asset_link_source, retention_until)
SELECT id, organization_id, installation_id, endpoint_id, event_id, sequence,
       agent_product, product_version, adapter_version, surface, native_event_name,
       native_schema_version, session_run_id, native_agent_id, native_tool_id,
       field_coverage, normalized_fields, native_payload_json, observed_at,
       asset_id, asset_version_id, asset_link_source, retention_until
FROM (
    SELECT e.*,
           row_number() OVER (
               PARTITION BY e.organization_id, e.endpoint_id, e.agent_product
               ORDER BY e.observed_at DESC, e.id DESC
           ) AS rn
    FROM runtime_events e
    WHERE e.native_event_name = 'AxivowOSProbe'
      AND e.endpoint_id IS NOT NULL
) ranked
WHERE rn <= 200
ON CONFLICT (organization_id, installation_id, event_id) DO NOTHING;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS endpoint_probe_events;
-- +goose StatementEnd
