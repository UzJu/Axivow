-- +goose Up
-- +goose StatementBegin
-- 计划级回滚（反向计划）：rollback 标记该计划是降级计划，parent_rollout_id
-- 指向生成它的源计划。源计划状态不被隐式改写，回滚结果由新计划的 target 表达。
ALTER TABLE agent_rollouts ADD COLUMN IF NOT EXISTS rollback boolean NOT NULL DEFAULT false;
ALTER TABLE agent_rollouts ADD COLUMN IF NOT EXISTS parent_rollout_id uuid
    REFERENCES agent_rollouts(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS agent_rollouts_parent_idx ON agent_rollouts (parent_rollout_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS agent_rollouts_parent_idx;
ALTER TABLE agent_rollouts DROP COLUMN IF EXISTS parent_rollout_id;
ALTER TABLE agent_rollouts DROP COLUMN IF EXISTS rollback;
-- +goose StatementEnd
