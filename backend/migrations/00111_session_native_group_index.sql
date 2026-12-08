-- +goose Up
-- +goose StatementBegin
-- 原生会话归一口径：一个 Claude Code native session 只对应一个会话行。
-- Hook 与 Mods 可能为同一 native session 派生不同的 os_user_id /
-- agent_instance_id，因此摄入（ensureSession）和会话列表（同会话分片合并）
-- 都按 (organization_id, endpoint_id, agent_product, native_session_id) 查找
-- 同组会话并按 (started_at, id) 取最早代表行。原唯一索引以 os_user_id、
-- agent_instance_id 为前缀，无法服务该查找。
CREATE INDEX IF NOT EXISTS agent_sessions_native_group_idx
    ON agent_sessions (organization_id, endpoint_id, agent_product, native_session_id, started_at, id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS agent_sessions_native_group_idx;
-- +goose StatementEnd
