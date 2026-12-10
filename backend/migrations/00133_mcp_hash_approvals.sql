-- +goose Up
-- 按哈希审批：审批绑定 (asset_id, hash_kind, hash)，而不是资产名称。
-- 同一资产出现新哈希时必须重新审批；撤销保留历史行，只把 status 置为 revoked。
CREATE TABLE IF NOT EXISTS asset_hash_approvals (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    asset_id        uuid        NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    hash_kind       text        NOT NULL CHECK (hash_kind IN ('content', 'source')),
    hash            text        NOT NULL CHECK (hash <> ''),
    status          text        NOT NULL DEFAULT 'approved' CHECK (status IN ('approved', 'revoked')),
    approved_by     text        NOT NULL DEFAULT '',
    approved_at     timestamptz,
    note            text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, asset_id, hash_kind, hash)
);
CREATE INDEX IF NOT EXISTS asset_hash_approvals_asset_idx
    ON asset_hash_approvals (organization_id, asset_id, status);

-- 运行时工具定义：从现有 MCP tool observations 与资产版本派生的最近观测快照。
-- 只保存哈希与有界元数据，不保存工具描述或输入 Schema 原文；approved_hash /
-- drift_status 由 asset_hash_approvals 对当前哈希比对得到。drift_status 为
-- unknown 表示没有可用的定义哈希，不能据此判定为安全。
CREATE TABLE IF NOT EXISTS runtime_tool_definitions (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id    uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    asset_id           uuid        NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    server             text        NOT NULL DEFAULT '',
    tool               text        NOT NULL,
    scope              text        NOT NULL DEFAULT '',
    content_hash       text        NOT NULL DEFAULT '',
    source_hash        text        NOT NULL DEFAULT '',
    description_hash   text        NOT NULL DEFAULT '',
    schema_hash        text        NOT NULL DEFAULT '',
    first_seen_at      timestamptz NOT NULL DEFAULT now(),
    last_seen_at       timestamptz NOT NULL DEFAULT now(),
    approved_hash      text        NOT NULL DEFAULT '',
    approved_hash_kind text        NOT NULL DEFAULT '',
    drift_status       text        NOT NULL DEFAULT 'unknown'
        CHECK (drift_status IN ('approved', 'unapproved', 'drift', 'unknown')),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, asset_id, server, tool, scope)
);
CREATE INDEX IF NOT EXISTS runtime_tool_definitions_lookup_idx
    ON runtime_tool_definitions (organization_id, server, tool, scope);

-- +goose Down
DROP TABLE IF EXISTS runtime_tool_definitions;
DROP TABLE IF EXISTS asset_hash_approvals;
