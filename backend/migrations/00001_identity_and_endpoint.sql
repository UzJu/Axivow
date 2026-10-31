-- +goose Up
-- +goose StatementBegin
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- 组织：首阶段每个部署只初始化一个组织，但所有行都带 organization_id，
-- 所有查询必须显式用组织 ID 限定作用域。
CREATE TABLE organizations (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- 单行 bootstrap 标记；禁止在已 seed 的库上重建默认管理员。
CREATE TABLE bootstrap_state (
    id          char(1)     PRIMARY KEY DEFAULT 'x' CHECK (id = 'x'),
    seed_done   boolean     NOT NULL DEFAULT false,
    seeded_at   timestamptz
);

-- 角色与权限：seed 固定系统角色，首阶段不提供自定义角色。
CREATE TABLE roles (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name         text NOT NULL UNIQUE,
    display_name text NOT NULL
);

CREATE TABLE permissions (
    id   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code text NOT NULL UNIQUE
);

CREATE TABLE role_permissions (
    role_id       uuid NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    permission_id uuid NOT NULL REFERENCES permissions(id) ON DELETE CASCADE,
    PRIMARY KEY (role_id, permission_id)
);

-- 用户：用户名在组织内唯一（归一化小写）。密码只存 bcrypt 哈希。
CREATE TABLE users (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id       uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    username              text        NOT NULL,
    username_normalized   text        NOT NULL,
    display_name          text        NOT NULL DEFAULT '',
    password_hash         text        NOT NULL,
    must_change_password  boolean     NOT NULL DEFAULT true,
    disabled_at           timestamptz,
    last_login_at         timestamptz,
    created_at            timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, username_normalized)
);

-- 首阶段每个用户仅绑定一个内置角色。
CREATE TABLE user_roles (
    user_id uuid NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    role_id uuid NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, role_id)
);

-- Web 会话：只存 token 与 CSRF 的 SHA-256 摘要。
CREATE TABLE web_sessions (
    token_hash    text        PRIMARY KEY,
    user_id       uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    organization_id uuid      NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    csrf_hash     text        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_seen_at  timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL,
    idle_timeout_seconds bigint NOT NULL DEFAULT 1800,
    revoked       boolean     NOT NULL DEFAULT false
);
CREATE INDEX web_sessions_user_idx ON web_sessions (user_id);

-- 审计：不记录密码、Cookie、原始 Skill 正文。
CREATE TABLE audit_records (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    actor_id       text        NOT NULL,
    actor_type     text        NOT NULL,
    action         text        NOT NULL,
    target_type    text        NOT NULL DEFAULT '',
    target_id      text        NOT NULL DEFAULT '',
    request_id     text        NOT NULL DEFAULT '',
    result         text        NOT NULL DEFAULT '',
    diff           jsonb,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_records_org_time_idx ON audit_records (organization_id, created_at DESC);

-- 一次性注册令牌：只存 SHA-256 摘要，默认最多使用一次。
CREATE TABLE enrollment_tokens (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    token_hash      text        NOT NULL UNIQUE,
    os              text        NOT NULL DEFAULT '',
    device_group_id uuid,
    expires_at      timestamptz NOT NULL,
    max_uses        integer     NOT NULL DEFAULT 1,
    use_count       integer     NOT NULL DEFAULT 0,
    consumed_at     timestamptz,
    created_by      uuid,
    revoked_at      timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);

-- 设备组。
CREATE TABLE endpoint_groups (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name            text        NOT NULL,
    labels          jsonb       NOT NULL DEFAULT '{}'::jsonb,
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, name)
);

-- 端点与安装实例。
CREATE TABLE endpoints (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    hostname         text        NOT NULL,
    os               text        NOT NULL,
    architecture     text        NOT NULL,
    group_id         uuid REFERENCES endpoint_groups(id) ON DELETE SET NULL,
    status           text        NOT NULL DEFAULT 'registered',
    policy_version   text        NOT NULL DEFAULT '',
    spool_depth      bigint      NOT NULL DEFAULT 0,
    last_heartbeat_at timestamptz,
    last_seen_at     timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX endpoints_org_idx ON endpoints (organization_id);

CREATE TABLE agent_installations (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    endpoint_id     uuid        NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    installation_id text        NOT NULL UNIQUE,
    agent_version   text        NOT NULL DEFAULT '',
    cert_serial     text        NOT NULL DEFAULT '',
    last_seen_at    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX agent_installations_endpoint_idx ON agent_installations (endpoint_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS agent_installations;
DROP TABLE IF EXISTS endpoints;
DROP TABLE IF EXISTS endpoint_groups;
DROP TABLE IF EXISTS enrollment_tokens;
DROP TABLE IF EXISTS audit_records;
DROP TABLE IF EXISTS web_sessions;
DROP TABLE IF EXISTS user_roles;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS role_permissions;
DROP TABLE IF EXISTS permissions;
DROP TABLE IF EXISTS roles;
DROP TABLE IF EXISTS bootstrap_state;
DROP TABLE IF EXISTS organizations;
-- +goose StatementEnd
