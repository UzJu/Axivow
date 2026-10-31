-- +goose Up
-- +goose StatementBegin
-- Agent 会话：Session 键为 (endpoint_id, os_user_id, agent_instance_id, product, native_session_id)。
CREATE TABLE agent_sessions (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id    uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    endpoint_id        uuid        NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    os_user_id         text        NOT NULL,
    agent_instance_id  text        NOT NULL,
    agent_product      text        NOT NULL,
    native_session_id  text        NOT NULL,
    session_id_source  text        NOT NULL DEFAULT 'native',
    status             text        NOT NULL DEFAULT 'active',
    cwd                text        NOT NULL DEFAULT '',
    transcript_path    text        NOT NULL DEFAULT '',
    parent_session_id  uuid,
    started_at         timestamptz NOT NULL DEFAULT now(),
    ended_at           timestamptz,
    last_event_at      timestamptz
);
CREATE INDEX agent_sessions_org_idx ON agent_sessions (organization_id, endpoint_id);

-- 运行时事件：以 (installation_id, event_id) 幂等去重。
CREATE TABLE runtime_events (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id    uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    installation_id    text        NOT NULL,
    endpoint_id        uuid        NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    session_id         uuid        REFERENCES agent_sessions(id) ON DELETE SET NULL,
    event_id           text        NOT NULL,
    sequence           bigint      NOT NULL,
    agent_product      text        NOT NULL,
    surface            text        NOT NULL,
    native_event_name  text        NOT NULL,
    normalized_fields  jsonb,
    native_payload_json jsonb,
    observed_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (installation_id, event_id)
);
CREATE INDEX runtime_events_org_session_idx ON runtime_events (organization_id, session_id, observed_at);

-- 策略决定。
CREATE TABLE policy_decisions (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id   uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    event_id          text        NOT NULL,
    policy_id         uuid,
    policy_version    text        NOT NULL DEFAULT '',
    rule_id           text        NOT NULL DEFAULT '',
    action            text        NOT NULL,
    control_point     text        NOT NULL DEFAULT '',
    reason            text        NOT NULL DEFAULT '',
    execution_status  text        NOT NULL DEFAULT '',
    observed_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX policy_decisions_event_idx ON policy_decisions (event_id);

-- 策略与版本。
CREATE TABLE policies (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name             text        NOT NULL,
    mode             text        NOT NULL DEFAULT 'observe',
    status           text        NOT NULL DEFAULT 'draft',
    current_revision integer     NOT NULL DEFAULT 0,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX policies_org_idx ON policies (organization_id);

CREATE TABLE policy_revisions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    policy_id       uuid        NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    revision        integer     NOT NULL,
    policy_yaml     text        NOT NULL,
    hash            text        NOT NULL,
    status          text        NOT NULL DEFAULT 'draft',
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (policy_id, revision)
);

-- 控制动作（Kill Switch / 卸载 / 恢复）。
CREATE TABLE control_actions (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    type             text        NOT NULL,
    target_type      text        NOT NULL,
    target_id        text        NOT NULL,
    status           text        NOT NULL DEFAULT 'requested',
    reason           text        NOT NULL DEFAULT '',
    idempotency_key  text        NOT NULL UNIQUE,
    created_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    completed_at     timestamptz
);
CREATE INDEX control_actions_org_idx ON control_actions (organization_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS control_actions;
DROP TABLE IF EXISTS policy_revisions;
DROP TABLE IF EXISTS policies;
DROP TABLE IF EXISTS policy_decisions;
DROP TABLE IF EXISTS runtime_events;
DROP TABLE IF EXISTS agent_sessions;
-- +goose StatementEnd
