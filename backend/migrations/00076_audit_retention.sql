-- +goose Up
-- +goose StatementBegin
-- 审计保留、法律保留与异步导出（P3.3）。
--
-- audit_events 按 organization_id 哈希分区，无法按 occurred_at 直接 DROP
-- PARTITION，因此保留清理只能删除行。为了让“删除前缀”后的保留链仍可校验，
-- audit_chain_prunes 记录每个组织已删除的连续前缀及其边界 hash；校验从边界
-- hash 继续，不把已删除的前缀误报为 missing_predecessor。

-- 异步导出任务的租约、重试与签名产物元数据。
ALTER TABLE audit_export_jobs ADD COLUMN attempts integer NOT NULL DEFAULT 0;
ALTER TABLE audit_export_jobs ADD COLUMN next_attempt_at timestamptz;
ALTER TABLE audit_export_jobs ADD COLUMN lease_until timestamptz;
ALTER TABLE audit_export_jobs ADD COLUMN signature_path text NOT NULL DEFAULT '';
ALTER TABLE audit_export_jobs ADD COLUMN signature text NOT NULL DEFAULT '';
ALTER TABLE audit_export_jobs ADD COLUMN key_id text NOT NULL DEFAULT '';
ALTER TABLE audit_export_jobs ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();

CREATE INDEX audit_export_jobs_claim_idx
    ON audit_export_jobs (status, next_attempt_at, created_at);

-- 法律保留：按住匹配范围阻止保留清理，直到 released_at 写入。
CREATE TABLE audit_legal_holds (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    scope           text        NOT NULL,
    action          text        NOT NULL DEFAULT '',
    target_type     text        NOT NULL DEFAULT '',
    target_id       text        NOT NULL DEFAULT '',
    from_seq        bigint      NOT NULL DEFAULT 0,
    to_seq          bigint      NOT NULL DEFAULT 0,
    reason          text        NOT NULL,
    created_by      text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    released_at     timestamptz,
    released_by     text        NOT NULL DEFAULT '',
    CHECK (scope IN ('global', 'action', 'target', 'range')),
    CHECK (scope <> 'action' OR action <> ''),
    CHECK (scope <> 'target' OR target_id <> '')
);
CREATE INDEX audit_legal_holds_org_active_idx
    ON audit_legal_holds (organization_id, released_at);

-- 保留前缀边界。每一行表示 [1, pruned_through_seq] 已被受控维护路径删除，
-- prev_hash 是被删除的最后一条事件的 hash，用于继续校验保留链。
CREATE TABLE audit_chain_prunes (
    organization_id    uuid        PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    pruned_through_seq bigint      NOT NULL,
    prev_hash          text        NOT NULL DEFAULT '',
    checkpoint_seq     bigint      NOT NULL DEFAULT 0,
    deleted_count      bigint      NOT NULL DEFAULT 0,
    pruned_at          timestamptz NOT NULL DEFAULT now()
);

-- 受控维护路径：只有同事务 SET LOCAL axivow.audit_maintenance='on' 时允许
-- DELETE；UPDATE 永远被拒绝。该开关是会话级的，不会泄漏到其他连接。
CREATE OR REPLACE FUNCTION audit_events_no_mutate() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE'
       AND current_setting('axivow.audit_maintenance', true) = 'on' THEN
        RETURN OLD;
    END IF;
    RAISE EXCEPTION 'audit_events is append-only: % is not allowed', TG_OP
        USING ERRCODE = 'restrict_violation';
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION audit_events_no_mutate() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is append-only: % is not allowed', TG_OP
        USING ERRCODE = 'restrict_violation';
END;
$$ LANGUAGE plpgsql;
DROP TABLE IF EXISTS audit_chain_prunes;
DROP TABLE IF EXISTS audit_legal_holds;
DROP INDEX IF EXISTS audit_export_jobs_claim_idx;
ALTER TABLE audit_export_jobs DROP COLUMN IF EXISTS updated_at;
ALTER TABLE audit_export_jobs DROP COLUMN IF EXISTS key_id;
ALTER TABLE audit_export_jobs DROP COLUMN IF EXISTS signature;
ALTER TABLE audit_export_jobs DROP COLUMN IF EXISTS signature_path;
ALTER TABLE audit_export_jobs DROP COLUMN IF EXISTS lease_until;
ALTER TABLE audit_export_jobs DROP COLUMN IF EXISTS next_attempt_at;
ALTER TABLE audit_export_jobs DROP COLUMN IF EXISTS attempts;
-- +goose StatementEnd
