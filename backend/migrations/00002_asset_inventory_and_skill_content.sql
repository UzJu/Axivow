-- +goose Up
-- +goose StatementBegin
-- 资产：组织级组件定义。observed 反映 Agent 现场观测，approved 是人工审批。
CREATE TABLE assets (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    asset_type      text        NOT NULL,
    name            text        NOT NULL,
    observed        boolean     NOT NULL DEFAULT true,
    approved        boolean     NOT NULL DEFAULT false,
    owner_id        uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX assets_org_type_idx ON assets (organization_id, asset_type);

-- 资产版本：以内容哈希唯一，不可变。
CREATE TABLE asset_versions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    asset_id        uuid        NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    version         text        NOT NULL,
    content_hash    text        NOT NULL,
    content_state   text        NOT NULL DEFAULT 'pending_upload',
    byte_size       bigint      NOT NULL DEFAULT 0,
    retention_until timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, asset_id, content_hash)
);
CREATE INDEX asset_versions_asset_idx ON asset_versions (asset_id);

-- 端点观测：一个端点对某资产在某 source scope 下的一次观测。
CREATE TABLE endpoint_asset_observations (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    endpoint_id      uuid        NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    asset_id         uuid        NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    asset_version_id uuid        REFERENCES asset_versions(id) ON DELETE SET NULL,
    source_scope     text        NOT NULL,
    source_key       text        NOT NULL,
    source_path      text        NOT NULL DEFAULT '',
    permission_state text        NOT NULL DEFAULT 'observed',
    state            text        NOT NULL DEFAULT 'observed',
    first_seen_at    timestamptz NOT NULL DEFAULT now(),
    last_seen_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (endpoint_id, source_scope, source_key)
);
CREATE INDEX endpoint_asset_obs_asset_idx ON endpoint_asset_observations (asset_id);

-- 资产关系。
CREATE TABLE asset_relationships (
    src_asset_id uuid        NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    dst_asset_id uuid        NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    relation     text        NOT NULL,
    version      text        NOT NULL DEFAULT '',
    PRIMARY KEY (src_asset_id, dst_asset_id, relation, version)
);

-- Skill 完整内容：不可变、以 SHA-256 唯一，BYTEA 走 TOAST。
CREATE TABLE skill_contents (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    sha256           text        NOT NULL,
    asset_version_id uuid        REFERENCES asset_versions(id) ON DELETE SET NULL,
    archive          bytea       NOT NULL,
    manifest         jsonb,
    byte_size        bigint      NOT NULL,
    retention_until  timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, sha256)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS skill_contents;
DROP TABLE IF EXISTS asset_relationships;
DROP TABLE IF EXISTS endpoint_asset_observations;
DROP TABLE IF EXISTS asset_versions;
DROP TABLE IF EXISTS assets;
-- +goose StatementEnd
