-- +goose Up
-- +goose StatementBegin
-- DeepSeek Harness 的 tools/pre-execute 与 tool/call 是同一次调用的执行前阶段。
-- 这里给连续会话判定任务增加可空 action_key：同一阶段只允许一个任务，后到的
-- 入口只推进既有任务，不创建第二份。
-- 为空时（旧任务、身份不足）沿用 (organization_id, event_id, trigger_kind,
-- policy_version) 的既有幂等键，不做文本或时间相近的合并。
ALTER TABLE runtime_judgment_jobs
    ADD COLUMN action_key text;

CREATE UNIQUE INDEX runtime_judgment_jobs_action_key_unique
    ON runtime_judgment_jobs (organization_id, action_key)
    WHERE action_key IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- 回退应用不删除已存任务或原始事件，只移除阶段键与唯一约束。
DROP INDEX IF EXISTS runtime_judgment_jobs_action_key_unique;
ALTER TABLE runtime_judgment_jobs DROP COLUMN IF EXISTS action_key;
-- +goose StatementEnd
