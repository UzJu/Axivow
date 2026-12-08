-- +goose Up
-- +goose StatementBegin
-- 审计列表/汇总查询的索引补强。
--
-- audit_records 列表按 (created_at DESC, id DESC) 做 keyset 分页；原索引不含
-- id，同一时间戳的多行需要增量排序，游标比较也无法完全下推。复合索引让排序
-- 和游标都走索引。
DROP INDEX IF EXISTS audit_records_org_time_idx;
CREATE INDEX IF NOT EXISTS audit_records_org_time_id_idx
    ON audit_records (organization_id, created_at DESC, id DESC);

-- audit_events 是 append-only 的哈希分区表。以下索引只服务读路径：
--   * target_id 单独过滤（既有索引以 target_type 为首列，无法单独用于 target_id）；
--   * approval_id 过滤：查询用 COALESCE(approval_id::text, '') 与文本比较以容错
--     非法 UUID，表达式索引必须与查询表达式逐字一致才能命中；
--   * outcome 过滤后按 seq 升序分页。
CREATE INDEX IF NOT EXISTS audit_events_org_target_id_idx
    ON audit_events (organization_id, target_id);
CREATE INDEX IF NOT EXISTS audit_events_org_approval_text_idx
    ON audit_events (organization_id, (COALESCE(approval_id::text, '')));
CREATE INDEX IF NOT EXISTS audit_events_org_outcome_seq_idx
    ON audit_events (organization_id, outcome, seq);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS audit_events_org_outcome_seq_idx;
DROP INDEX IF EXISTS audit_events_org_approval_text_idx;
DROP INDEX IF EXISTS audit_events_org_target_id_idx;
DROP INDEX IF EXISTS audit_records_org_time_id_idx;
CREATE INDEX IF NOT EXISTS audit_records_org_time_idx
    ON audit_records (organization_id, created_at DESC);
-- +goose StatementEnd
