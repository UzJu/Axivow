-- +goose Up
-- +goose StatementBegin
-- 审批中心已移除，审计账本不再记录 approval_id；删除列与对应表达式索引。
DROP INDEX IF EXISTS audit_events_org_approval_text_idx;
ALTER TABLE audit_events DROP COLUMN IF EXISTS approval_id;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS approval_id uuid;
CREATE INDEX IF NOT EXISTS audit_events_org_approval_text_idx
    ON audit_events (organization_id, (COALESCE(approval_id::text, '')));
-- +goose StatementEnd
