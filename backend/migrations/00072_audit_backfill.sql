-- +goose Up
-- +goose StatementBegin
-- 旧 audit_records 回填：不伪造哈希链，也不改写旧表。
-- audit_records_legacy 是只读兼容视图，Go 回填任务按 legacy_record_id 幂等写入
-- audit_events；新表哈希链只从真实新事件开始建立。
CREATE VIEW audit_records_legacy AS
SELECT id,
       organization_id,
       actor_id,
       actor_type,
       action,
       target_type,
       target_id,
       request_id,
       result,
       diff,
       created_at
FROM audit_records;

-- 视图按只读用途发布；显式收回写权限，防止误把兼容视图当作审计写入口。
REVOKE INSERT, UPDATE, DELETE ON audit_records_legacy FROM PUBLIC;

ALTER TABLE audit_events
    ADD COLUMN IF NOT EXISTS legacy_record_id uuid;

-- 分区表的唯一索引必须包含分区键 organization_id；按组织唯一即等价于
-- 每条 legacy 记录只能回填一次。
CREATE UNIQUE INDEX IF NOT EXISTS audit_events_legacy_record_idx
    ON audit_events (organization_id, legacy_record_id)
    WHERE legacy_record_id IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS audit_events_legacy_record_idx;
ALTER TABLE audit_events DROP COLUMN IF EXISTS legacy_record_id;
DROP VIEW IF EXISTS audit_records_legacy;
-- +goose StatementEnd
