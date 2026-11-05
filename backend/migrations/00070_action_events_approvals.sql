-- +goose Up
-- +goose StatementBegin
-- ControlAction 事件流：状态迁移的不可变时间线，append-only。
-- seq 由 Go 侧按 action 维度递增；唯一约束防止重复写入同一迁移事件。
CREATE TABLE control_action_events (
    id              bigserial   PRIMARY KEY,
    organization_id uuid        NOT NULL,
    action_id       uuid        NOT NULL REFERENCES control_actions(id) ON DELETE RESTRICT,
    seq             bigint      NOT NULL,
    event_type      text        NOT NULL,
    from_status     text        NOT NULL DEFAULT '',
    to_status       text        NOT NULL DEFAULT '',
    actor_type      text        NOT NULL DEFAULT '',
    actor_id        text        NOT NULL DEFAULT '',
    reason          text        NOT NULL DEFAULT '',
    payload         jsonb       NOT NULL DEFAULT '{}',
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (action_id, seq)
);
CREATE INDEX control_action_events_org_created_idx
    ON control_action_events (organization_id, created_at DESC);

CREATE FUNCTION control_action_events_no_mutate() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'control_action_events is append-only: % is not allowed', TG_OP
        USING ERRCODE = 'restrict_violation';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER control_action_events_no_mutate
    BEFORE UPDATE OR DELETE ON control_action_events
    FOR EACH ROW EXECUTE FUNCTION control_action_events_no_mutate();

-- 审批申请：绑定动作类型、目标与参数哈希；改目标/参数必须重新申请。
CREATE TABLE approval_requests (
    id                 uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id    uuid        NOT NULL,
    action_type        text        NOT NULL,
    target_type        text        NOT NULL,
    target_id          text        NOT NULL,
    params_hash        text        NOT NULL,
    intent_hash        text        NOT NULL,
    requested_by       text        NOT NULL,
    required_approvals integer     NOT NULL DEFAULT 1,
    approver_role      text        NOT NULL DEFAULT '',
    status             text        NOT NULL DEFAULT 'pending',
    reason             text        NOT NULL DEFAULT '',
    expires_at         timestamptz NOT NULL,
    decided_at         timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT approval_requests_required_approvals_check CHECK (required_approvals > 0),
    CONSTRAINT approval_requests_status_check
        CHECK (status IN ('pending', 'approved', 'denied', 'expired', 'revoked'))
);
CREATE INDEX approval_requests_org_status_created_idx
    ON approval_requests (organization_id, status, created_at DESC);
CREATE INDEX approval_requests_org_target_idx
    ON approval_requests (organization_id, target_type, target_id);

-- 审批 grant：单次消费、绑定参数哈希、默认短 TTL；发起人不得审批自己的请求
-- （由授权层校验，数据库只保证结构完整）。
CREATE TABLE approval_grants (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    request_id      uuid        NOT NULL REFERENCES approval_requests(id) ON DELETE RESTRICT,
    organization_id uuid        NOT NULL,
    approved_by     text        NOT NULL,
    params_hash     text        NOT NULL,
    granted_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL,
    consumed_at     timestamptz,
    revoked_at      timestamptz,
    reason          text        NOT NULL DEFAULT ''
);
CREATE INDEX approval_grants_org_request_idx
    ON approval_grants (organization_id, request_id);
CREATE INDEX approval_grants_org_expires_idx
    ON approval_grants (organization_id, expires_at);

-- 组织级批量动作：展开为逐端点子动作（control_actions.parent_batch_id）。
CREATE TABLE control_action_batches (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL,
    action_type     text        NOT NULL,
    target_type     text        NOT NULL,
    target_count    integer     NOT NULL DEFAULT 0,
    status          text        NOT NULL DEFAULT 'requested',
    created_by      text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX control_action_batches_org_created_idx
    ON control_action_batches (organization_id, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS control_action_batches;
DROP TABLE IF EXISTS approval_grants;
DROP TABLE IF EXISTS approval_requests;
DROP TRIGGER IF EXISTS control_action_events_no_mutate ON control_action_events;
DROP FUNCTION IF EXISTS control_action_events_no_mutate();
DROP TABLE IF EXISTS control_action_events;
-- +goose StatementEnd
