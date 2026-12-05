-- +goose Up
-- +goose StatementBegin
-- 多 Agent 委派授权已从产品移除：撤销不再有管理入口和运行时判定。
DROP TABLE IF EXISTS agent_delegations;
DELETE FROM permissions WHERE code IN ('agents:read', 'agents:delegate');
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
INSERT INTO permissions (code) VALUES ('agents:read'), ('agents:delegate') ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name IN ('platform_admin', 'security_admin', 'security_analyst') AND p.code = 'agents:read'
ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name IN ('platform_admin', 'security_admin') AND p.code = 'agents:delegate'
ON CONFLICT DO NOTHING;

CREATE TABLE agent_delegations (
    id                   uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id      uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    parent_agent_id      text        NOT NULL,
    child_agent_id       text        NOT NULL,
    product              text        NOT NULL DEFAULT '',
    allowed_actions      text[]      NOT NULL DEFAULT '{}',
    resource_scope       jsonb       NOT NULL DEFAULT '{}'::jsonb,
    max_ttl_seconds      integer     NOT NULL CHECK (max_ttl_seconds > 0),
    parent_delegation_id uuid        REFERENCES agent_delegations(id) ON DELETE SET NULL,
    created_by           text        NOT NULL DEFAULT '',
    created_at           timestamptz NOT NULL DEFAULT now(),
    expires_at           timestamptz NOT NULL,
    revoked_at           timestamptz,
    CONSTRAINT agent_delegations_distinct_agents CHECK (parent_agent_id <> child_agent_id),
    CONSTRAINT agent_delegations_has_actions CHECK (cardinality(allowed_actions) >= 1),
    CONSTRAINT agent_delegations_expiry_after_create CHECK (expires_at > created_at)
);
CREATE INDEX IF NOT EXISTS agent_delegations_org_created_idx
    ON agent_delegations (organization_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS agent_delegations_org_child_idx
    ON agent_delegations (organization_id, child_agent_id)
    WHERE revoked_at IS NULL;
CREATE INDEX IF NOT EXISTS agent_delegations_org_parent_idx
    ON agent_delegations (organization_id, parent_agent_id);
CREATE INDEX IF NOT EXISTS agent_delegations_parent_delegation_idx
    ON agent_delegations (parent_delegation_id)
    WHERE parent_delegation_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS agent_delegations_expires_idx
    ON agent_delegations (expires_at)
    WHERE revoked_at IS NULL;
-- +goose StatementEnd
