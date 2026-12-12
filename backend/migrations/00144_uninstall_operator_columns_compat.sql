-- +goose Up
-- 与 00143 同类问题：在旧分支上跑过的数据库可能已记录过 goose 版本 127，
-- 使 127_uninstall_operator_reports 被当成已应用而跳过，缺少其结构变更。
-- 这里只补结构性 DDL；127 的历史数据纠正语句不在受影响库上重放，避免把
-- 修复后真实 verified 的卸载动作再次降级。
ALTER TABLE control_actions ADD COLUMN IF NOT EXISTS uninstall_token_hash text;
ALTER TABLE agent_installations ADD COLUMN IF NOT EXISTS last_heartbeat_at timestamptz;

-- +goose Down
-- 与 127 相同：回滚不删除这两列。
SELECT 1;
