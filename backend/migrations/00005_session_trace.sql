-- +goose Up
-- +goose StatementBegin
-- Session 复合键唯一：同一安装实例的同一原生 Session 只建一行。
CREATE UNIQUE INDEX IF NOT EXISTS agent_sessions_key_idx
    ON agent_sessions (endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id);

-- Trace 查询按 Session 时间排序。
CREATE INDEX IF NOT EXISTS runtime_events_session_time_idx
    ON runtime_events (organization_id, session_id, observed_at);

-- 策略决定按 Session 关联查询。
ALTER TABLE policy_decisions ADD COLUMN IF NOT EXISTS session_id uuid;
CREATE INDEX IF NOT EXISTS policy_decisions_session_idx
    ON policy_decisions (organization_id, session_id, observed_at);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS policy_decisions_session_idx;
ALTER TABLE policy_decisions DROP COLUMN IF EXISTS session_id;
DROP INDEX IF EXISTS runtime_events_session_time_idx;
DROP INDEX IF EXISTS agent_sessions_key_idx;
-- +goose StatementEnd
