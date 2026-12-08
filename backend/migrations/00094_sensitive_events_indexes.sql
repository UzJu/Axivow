-- +goose Up
-- +goose StatementBegin
-- 敏感信息页（GET /api/v1/sensitive-events）只查询带 `_axivow_dlp` 元数据的
-- 运行时事件，并按 (observed_at DESC, event_id DESC) 分页。部分索引把扫描
-- 限制在 DLP 事件子集，且键序与列表 ORDER BY 一致，使 LIMIT/OFFSET 翻页和
-- count / facets 聚合都能走索引而不是全表扫描。
--
-- 谓词写成 jsonb_exists(...) 而不是 `?` 运算符：两者语义完全一致，但 `?`
-- 的选择率估算固定约 63%，会让规划器低估部分索引收益；函数形式使用默认
-- 选择率，count/facets 查询能稳定选择该索引。
CREATE INDEX IF NOT EXISTS runtime_events_sensitive_observed_idx
    ON runtime_events (organization_id, observed_at DESC, event_id DESC)
    WHERE jsonb_exists(normalized_fields, '_axivow_dlp');

-- 类别过滤与类别 facet 对 `_axivow_dlp.categories` 数组做 `?` 包含判断。
-- 表达式 GIN 索引只收录这个小数组（jsonb_ops 才支持 `?`，不能用 jsonb_path_ops），
-- 避免为了单个类别条件读取和展开整行 jsonb。
CREATE INDEX IF NOT EXISTS runtime_events_sensitive_categories_idx
    ON runtime_events USING gin ((normalized_fields->'_axivow_dlp'->'categories'))
    WHERE jsonb_exists(normalized_fields, '_axivow_dlp');
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_events_sensitive_categories_idx;
DROP INDEX IF EXISTS runtime_events_sensitive_observed_idx;
-- +goose StatementEnd
