-- +goose Up
-- +goose StatementBegin
-- 审计账本：append-only，每组织一条哈希链。分区键为 organization_id，
-- 因此主键与唯一约束都必须包含 organization_id。
-- 约束：hash = SHA-256(prev_hash || canonical_json(fields))，由 Go 侧计算；
-- 数据库只负责持久化、序号唯一与禁止改写。
CREATE TABLE audit_events (
    id                uuid        NOT NULL DEFAULT gen_random_uuid(),
    organization_id   uuid        NOT NULL,
    seq               bigint      NOT NULL,
    occurred_at       timestamptz NOT NULL DEFAULT now(),
    recorded_at       timestamptz NOT NULL DEFAULT now(),
    source            text        NOT NULL,
    actor_type        text        NOT NULL,
    actor_id          text        NOT NULL DEFAULT '',
    actor_snapshot    jsonb       NOT NULL DEFAULT '{}',
    on_behalf_of      text        NOT NULL DEFAULT '',
    action            text        NOT NULL,
    action_version    text        NOT NULL DEFAULT '',
    target_type       text        NOT NULL DEFAULT '',
    target_id         text        NOT NULL DEFAULT '',
    target_snapshot   jsonb       NOT NULL DEFAULT '{}',
    outcome           text        NOT NULL,
    reason_code       text        NOT NULL DEFAULT '',
    reason            text        NOT NULL DEFAULT '',
    request_id        text        NOT NULL DEFAULT '',
    trace_id          text        NOT NULL DEFAULT '',
    command_id        text        NOT NULL DEFAULT '',
    approval_id       uuid,
    payload           jsonb       NOT NULL DEFAULT '{}',
    redaction_version text        NOT NULL DEFAULT '',
    prev_hash         text        NOT NULL DEFAULT '',
    hash              text        NOT NULL,
    signature         text        NOT NULL DEFAULT '',
    key_id            text        NOT NULL DEFAULT '',
    chain_id          text        NOT NULL DEFAULT '',
    PRIMARY KEY (organization_id, id),
    UNIQUE (organization_id, seq)
) PARTITION BY HASH (organization_id);

CREATE TABLE audit_events_p0 PARTITION OF audit_events FOR VALUES WITH (MODULUS 8, REMAINDER 0);
CREATE TABLE audit_events_p1 PARTITION OF audit_events FOR VALUES WITH (MODULUS 8, REMAINDER 1);
CREATE TABLE audit_events_p2 PARTITION OF audit_events FOR VALUES WITH (MODULUS 8, REMAINDER 2);
CREATE TABLE audit_events_p3 PARTITION OF audit_events FOR VALUES WITH (MODULUS 8, REMAINDER 3);
CREATE TABLE audit_events_p4 PARTITION OF audit_events FOR VALUES WITH (MODULUS 8, REMAINDER 4);
CREATE TABLE audit_events_p5 PARTITION OF audit_events FOR VALUES WITH (MODULUS 8, REMAINDER 5);
CREATE TABLE audit_events_p6 PARTITION OF audit_events FOR VALUES WITH (MODULUS 8, REMAINDER 6);
CREATE TABLE audit_events_p7 PARTITION OF audit_events FOR VALUES WITH (MODULUS 8, REMAINDER 7);

CREATE INDEX audit_events_org_occurred_idx
    ON audit_events (organization_id, occurred_at DESC);
CREATE INDEX audit_events_org_action_occurred_idx
    ON audit_events (organization_id, action, occurred_at DESC);
CREATE INDEX audit_events_org_target_idx
    ON audit_events (organization_id, target_type, target_id);
CREATE INDEX audit_events_org_command_idx
    ON audit_events (organization_id, command_id);
CREATE INDEX audit_events_org_request_idx
    ON audit_events (organization_id, request_id);

-- 链头：行锁分配 next_seq，避免并发写入产生断链或重复序号。
CREATE TABLE audit_chain_heads (
    organization_id uuid        PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    next_seq        bigint      NOT NULL DEFAULT 1,
    last_hash       text        NOT NULL DEFAULT '',
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- 检查点：对某一 seq 的链状态签名锚定，支持范围校验与导出。
CREATE TABLE audit_checkpoints (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL,
    seq             bigint      NOT NULL,
    hash            text        NOT NULL,
    signature       text        NOT NULL DEFAULT '',
    key_id          text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, seq)
);

-- 异步签名导出任务（JSONL），产物只记录路径与摘要，不落审计原文。
CREATE TABLE audit_export_jobs (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL,
    status          text        NOT NULL DEFAULT 'pending',
    filter          jsonb       NOT NULL DEFAULT '{}',
    format          text        NOT NULL DEFAULT 'jsonl',
    requested_by    text        NOT NULL DEFAULT '',
    artifact_path   text        NOT NULL DEFAULT '',
    artifact_sha256 text        NOT NULL DEFAULT '',
    error           text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    started_at      timestamptz,
    completed_at    timestamptz
);
CREATE INDEX audit_export_jobs_org_created_idx
    ON audit_export_jobs (organization_id, created_at DESC);

-- append-only：任何 UPDATE/DELETE 都必须失败，而不是静默忽略。
CREATE FUNCTION audit_events_no_mutate() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is append-only: % is not allowed', TG_OP
        USING ERRCODE = 'restrict_violation';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER audit_events_no_mutate
    BEFORE UPDATE OR DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_no_mutate();
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TRIGGER IF EXISTS audit_events_no_mutate ON audit_events;
DROP FUNCTION IF EXISTS audit_events_no_mutate();
DROP TABLE IF EXISTS audit_events;
DROP TABLE IF EXISTS audit_export_jobs;
DROP TABLE IF EXISTS audit_checkpoints;
DROP TABLE IF EXISTS audit_chain_heads;
-- +goose StatementEnd
