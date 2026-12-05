-- +goose Up
-- +goose StatementBegin
-- 审批中心已从产品维度移除：控制动作授权通过后直接以 approved 创建，
-- 不再产生审批申请或审批 grant。删除外键列后再删除两张审批表。
ALTER TABLE control_actions DROP COLUMN IF EXISTS approval_grant_id;
ALTER TABLE control_actions DROP COLUMN IF EXISTS approval_request_id;
DROP TABLE IF EXISTS approval_grants;
DROP TABLE IF EXISTS approval_requests;

-- 清理历史角色权限矩阵中已移除的权限码。
DELETE FROM permissions WHERE code IN ('approvals:read', 'approvals:grant', 'approvals:revoke');
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE control_actions
    ADD COLUMN IF NOT EXISTS approval_request_id uuid,
    ADD COLUMN IF NOT EXISTS approval_grant_id   uuid;

CREATE TABLE IF NOT EXISTS approval_requests (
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
CREATE INDEX IF NOT EXISTS approval_requests_org_status_created_idx
    ON approval_requests (organization_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS approval_requests_org_target_idx
    ON approval_requests (organization_id, target_type, target_id);

CREATE TABLE IF NOT EXISTS approval_grants (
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
CREATE INDEX IF NOT EXISTS approval_grants_org_request_idx
    ON approval_grants (organization_id, request_id);
CREATE INDEX IF NOT EXISTS approval_grants_org_expires_idx
    ON approval_grants (organization_id, expires_at);

INSERT INTO permissions (code) VALUES ('approvals:read'), ('approvals:grant'), ('approvals:revoke')
ON CONFLICT DO NOTHING;
-- +goose StatementEnd
