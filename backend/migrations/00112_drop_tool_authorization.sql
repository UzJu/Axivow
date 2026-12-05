-- +goose Up
-- +goose StatementBegin
-- 工具与数据授权已从产品移除：不再有授权注册表、工具审批上下文或审批产生的
-- 授权关联。历史审批请求保留其余字段以便审计追溯；本迁移不删除审批记录。
DROP TABLE IF EXISTS tool_grants;
DROP INDEX IF EXISTS approval_requests_pending_tool_idx;
ALTER TABLE approval_requests DROP COLUMN IF EXISTS tool_context;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- 仅恢复表结构（不含数据）：回退 00075–00087 需要该表存在，这里按移除前的
-- 最终结构重建空表。
ALTER TABLE approval_requests
    ADD COLUMN IF NOT EXISTS tool_context jsonb NOT NULL DEFAULT '{}'::jsonb;

CREATE INDEX IF NOT EXISTS approval_requests_pending_tool_idx
    ON approval_requests (organization_id, action_type, params_hash)
    WHERE status = 'pending';

CREATE TABLE IF NOT EXISTS tool_grants (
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
    created_at       timestamptz NOT NULL DEFAULT now(),
    params_hash      text        NOT NULL DEFAULT '',
    approval_request_id uuid REFERENCES approval_requests(id) ON DELETE SET NULL,
    CONSTRAINT tool_grants_allowed_actions_valid
        CHECK (allowed_actions <@ ARRAY['execute', 'read', 'write', 'network', 'data:read', 'data:egress']::text[])
);

CREATE INDEX IF NOT EXISTS tool_grants_principal_idx
    ON tool_grants (organization_id, principal_type, principal_id);
CREATE INDEX IF NOT EXISTS tool_grants_product_pattern_idx
    ON tool_grants (organization_id, product, tool_pattern);
CREATE INDEX IF NOT EXISTS tool_grants_expires_idx
    ON tool_grants (expires_at)
    WHERE expires_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS tool_grants_org_pattern_prefix_idx
    ON tool_grants (organization_id, tool_pattern text_pattern_ops);
CREATE INDEX IF NOT EXISTS tool_grants_approval_request_idx
    ON tool_grants (approval_request_id)
    WHERE approval_request_id IS NOT NULL;
-- +goose StatementEnd
