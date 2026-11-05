-- +goose Up
-- +goose StatementBegin
-- 工具与数据授权（计划 19 的 4.1.1）。每条 grant 绑定 principal + product +
-- tool_pattern；allowed_actions 限定可执行动作，resource_scope 限定路径/host/
-- 资产/数据分类。effect=deny 的 grant 表示显式拒绝，优先于 allow。
-- constraints 只支持 max_bytes、ttl_seconds、approval_required；调用次数上限
-- （max_calls）尚未实现计数，写入非零值会被领域层拒绝，避免假装已执行。
CREATE TABLE tool_grants (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    principal_type   text        NOT NULL CHECK (principal_type IN ('agent', 'user', 'system')),
    principal_id     text        NOT NULL,
    product          text        NOT NULL DEFAULT '',
    tool_pattern     text        NOT NULL,
    allowed_actions  text[]      NOT NULL DEFAULT '{}',
    effect           text        NOT NULL DEFAULT 'allow' CHECK (effect IN ('allow', 'deny')),
    resource_scope   jsonb       NOT NULL DEFAULT '{}'::jsonb,
    constraints      jsonb       NOT NULL DEFAULT '{}'::jsonb,
    source           text        NOT NULL CHECK (source IN ('policy', 'approval', 'builtin_safe')),
    expires_at       timestamptz,
    revoked_at       timestamptz,
    created_by       text        NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS tool_grants_principal_idx
    ON tool_grants (organization_id, principal_type, principal_id);

CREATE INDEX IF NOT EXISTS tool_grants_product_pattern_idx
    ON tool_grants (organization_id, product, tool_pattern);

CREATE INDEX IF NOT EXISTS tool_grants_expires_idx
    ON tool_grants (expires_at)
    WHERE expires_at IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS tool_grants_expires_idx;
DROP INDEX IF EXISTS tool_grants_product_pattern_idx;
DROP INDEX IF EXISTS tool_grants_principal_idx;
DROP TABLE IF EXISTS tool_grants;
-- +goose StatementEnd
