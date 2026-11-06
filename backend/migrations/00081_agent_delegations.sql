-- +goose Up
-- +goose StatementBegin
-- 多 Agent 委派授权：父 Agent 实例把自身权限的一个子集授予子 Agent 实例，
-- 防止 subagent/委派链绕过父级权限。子级的 allowed_actions、resource_scope
-- 和剩余 TTL 都不得超过父级（领域层强制）；parent_delegation_id 记录链式
-- 委派的来源，便于审计与撤销传播。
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

-- 列表按组织 + 创建时间倒序分页。
CREATE INDEX IF NOT EXISTS agent_delegations_org_created_idx
    ON agent_delegations (organization_id, created_at DESC, id DESC);

-- 运行时按子 Agent（installation/agent instance）查找有效委派。
CREATE INDEX IF NOT EXISTS agent_delegations_org_child_idx
    ON agent_delegations (organization_id, child_agent_id)
    WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS agent_delegations_org_parent_idx
    ON agent_delegations (organization_id, parent_agent_id);

-- 链式委派的父记录引用；撤销父级不会级联删除子记录（子级自身也会因父级
-- 失效而在校验时被拒绝）。
CREATE INDEX IF NOT EXISTS agent_delegations_parent_delegation_idx
    ON agent_delegations (parent_delegation_id)
    WHERE parent_delegation_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS agent_delegations_expires_idx
    ON agent_delegations (expires_at)
    WHERE revoked_at IS NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS agent_delegations_expires_idx;
DROP INDEX IF EXISTS agent_delegations_parent_delegation_idx;
DROP INDEX IF EXISTS agent_delegations_org_parent_idx;
DROP INDEX IF EXISTS agent_delegations_org_child_idx;
DROP INDEX IF EXISTS agent_delegations_org_created_idx;
DROP TABLE IF EXISTS agent_delegations;
-- +goose StatementEnd
