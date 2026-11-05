-- +goose Up
-- +goose StatementBegin
-- ControlAction 生命周期：幂等键按组织作用域，intent 创建后不可修改。
-- 现有 created_by 是 uuid（创建人），保持类型不变；新增 actor 字段用于
-- 非用户主体（agent/system）与旧行未知主体的显式表达。
ALTER TABLE control_actions DROP CONSTRAINT IF EXISTS control_actions_idempotency_key_key;

CREATE UNIQUE INDEX IF NOT EXISTS control_actions_org_idempotency_idx
    ON control_actions (organization_id, idempotency_key);

ALTER TABLE control_actions
    ADD COLUMN IF NOT EXISTS intent_hash            text        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS expires_at             timestamptz,
    ADD COLUMN IF NOT EXISTS approval_request_id    uuid,
    ADD COLUMN IF NOT EXISTS approval_grant_id      uuid,
    ADD COLUMN IF NOT EXISTS required_capability    text        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS delivered_at           timestamptz,
    ADD COLUMN IF NOT EXISTS result_evidence        jsonb       NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS parent_batch_id        uuid,
    ADD COLUMN IF NOT EXISTS state_version          bigint      NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS updated_at             timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN IF NOT EXISTS created_by_actor_type  text        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS created_by_actor_id    text        NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS control_actions_org_status_created_idx
    ON control_actions (organization_id, status, created_at);
CREATE INDEX IF NOT EXISTS control_actions_org_expires_idx
    ON control_actions (organization_id, expires_at)
    WHERE expires_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS control_actions_org_parent_batch_idx
    ON control_actions (organization_id, parent_batch_id)
    WHERE parent_batch_id IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS control_actions_org_parent_batch_idx;
DROP INDEX IF EXISTS control_actions_org_expires_idx;
DROP INDEX IF EXISTS control_actions_org_status_created_idx;

ALTER TABLE control_actions
    DROP COLUMN IF EXISTS created_by_actor_id,
    DROP COLUMN IF EXISTS created_by_actor_type,
    DROP COLUMN IF EXISTS updated_at,
    DROP COLUMN IF EXISTS state_version,
    DROP COLUMN IF EXISTS parent_batch_id,
    DROP COLUMN IF EXISTS result_evidence,
    DROP COLUMN IF EXISTS delivered_at,
    DROP COLUMN IF EXISTS required_capability,
    DROP COLUMN IF EXISTS approval_grant_id,
    DROP COLUMN IF EXISTS approval_request_id,
    DROP COLUMN IF EXISTS expires_at,
    DROP COLUMN IF EXISTS intent_hash;

DROP INDEX IF EXISTS control_actions_org_idempotency_idx;

-- 恢复迁移前的全局唯一约束。若回滚前已存在跨组织重复的 idempotency_key，
-- 此步会失败；这与原 schema 的全局唯一语义一致，需人工处理重复数据后再回滚。
ALTER TABLE control_actions
    ADD CONSTRAINT control_actions_idempotency_key_key UNIQUE (idempotency_key);
-- +goose StatementEnd
