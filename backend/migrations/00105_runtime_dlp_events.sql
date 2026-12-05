-- +goose Up
-- +goose StatementBegin
-- 敏感信息页（GET /api/v1/sensitive-events）的专用读模型。此前页面每次请求都要
-- 在数百万行的 runtime_events 上做 `_axivow_dlp` JSON 条件过滤、类别展开聚合
-- 并回表读取整行 jsonb，是页面延迟的根因。runtime_dlp_events 只保存带
-- `_axivow_dlp` 元数据的事件（量级远小于原始表），由 IngestEvents 在同一事务
-- 内写入；列表、count、facets 与 reveal 只读这张表。
--
-- 原始 runtime_events 仍是 Trace/Detection 的证据日志，本迁移不删除、不修改
-- 任何原始行。写入入口的 Go 投影见 storage/postgres/dlp_projection.go。
--
-- 外键说明：
--   * organization_id 级联删除，保证租户清理路径同时收敛投影。
--   * (installation_id, event_id) 引用 runtime_events 的唯一键，
--     ON DELETE CASCADE 让保留期清理（DeleteExpiredRuntime）删除原始行时
--     自动移除投影，敏感信息页不会展示已过保留期的数据；投影行也只可能
--     存在于原始行存在期间。
--   * endpoint/session/asset 外键与原始表保持相同的删除语义，避免投影与原始
--     行的归属字段漂移。
CREATE TABLE IF NOT EXISTS runtime_dlp_events (
    organization_id   uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    event_id          text        NOT NULL,
    installation_id   text        NOT NULL,
    endpoint_id       uuid        REFERENCES endpoints(id) ON DELETE CASCADE,
    session_id        uuid        REFERENCES agent_sessions(id) ON DELETE SET NULL,
    agent_product     text        NOT NULL DEFAULT '',
    native_event_name text        NOT NULL DEFAULT '',
    observed_at       timestamptz NOT NULL,
    -- 由 `_axivow_dlp.applied` 预计算的读侧动作分类：applied | detected。
    -- 与旧读路径 `->>'applied' = 'true'` 完全等价（其余取值一律 detected）。
    action            text        NOT NULL,
    -- 从 `_axivow_dlp.categories` 展开的文本数组；保留重复项（旧 facets 逐元素
    -- 计数），非数组的损坏元数据投影为空数组。
    categories        text[]      NOT NULL DEFAULT '{}',
    normalized_fields jsonb,
    native_payload_json jsonb,
    asset_id          uuid        REFERENCES assets(id) ON DELETE SET NULL,
    asset_version_id  uuid        REFERENCES asset_versions(id) ON DELETE SET NULL,
    PRIMARY KEY (organization_id, event_id),
    -- 与原始表唯一键一致；同时为级联删除提供被引用列索引。
    FOREIGN KEY (installation_id, event_id)
        REFERENCES runtime_events (installation_id, event_id) ON DELETE CASCADE
);

-- 列表分页与 facets/Total 的主扫描路径，键序与
-- ORDER BY observed_at DESC, event_id DESC 一致。
CREATE INDEX IF NOT EXISTS runtime_dlp_events_read_idx
    ON runtime_dlp_events (organization_id, observed_at DESC, event_id DESC);

-- 类别过滤走数组包含判断（@>），GIN array_ops 覆盖。
CREATE INDEX IF NOT EXISTS runtime_dlp_events_categories_idx
    ON runtime_dlp_events USING gin (categories);

-- 按端点过滤。
CREATE INDEX IF NOT EXISTS runtime_dlp_events_endpoint_idx
    ON runtime_dlp_events (organization_id, endpoint_id, observed_at DESC);

-- 按原生事件名过滤。
CREATE INDEX IF NOT EXISTS runtime_dlp_events_event_idx
    ON runtime_dlp_events (organization_id, native_event_name, observed_at DESC);
-- +goose StatementEnd

-- +goose StatementBegin
-- 一次性回填：把 runtime_events 中带 `_axivow_dlp` 的历史行投影到新表。
-- 只 INSERT ... ON CONFLICT DO NOTHING，重复执行幂等；不删除、不修改原始行。
-- action/categories 的派生规则与 Go 投影保持一致；categories 非数组时为空数组
-- （与旧 facets 的 jsonb_typeof 保护等价）。
INSERT INTO runtime_dlp_events
    (organization_id, event_id, installation_id, endpoint_id, session_id,
     agent_product, native_event_name, observed_at, action, categories,
     normalized_fields, native_payload_json, asset_id, asset_version_id)
SELECT e.organization_id, e.event_id, e.installation_id, e.endpoint_id, e.session_id,
       e.agent_product, e.native_event_name, e.observed_at,
       CASE WHEN e.normalized_fields->'_axivow_dlp'->>'applied' = 'true'
            THEN 'applied' ELSE 'detected' END,
       CASE WHEN jsonb_typeof(e.normalized_fields->'_axivow_dlp'->'categories') = 'array'
            THEN ARRAY(SELECT value
                       FROM jsonb_array_elements_text(e.normalized_fields->'_axivow_dlp'->'categories') AS t(value)
                       WHERE value IS NOT NULL)
            ELSE ARRAY[]::text[] END,
       e.normalized_fields, e.native_payload_json, e.asset_id, e.asset_version_id
FROM runtime_events e
WHERE jsonb_exists(e.normalized_fields, '_axivow_dlp')
ON CONFLICT (organization_id, event_id) DO NOTHING;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS runtime_dlp_events;
-- +goose StatementEnd
