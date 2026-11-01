-- +goose Up
-- 产品原生标识：Cursor 的 tool_use_id/tool_call_id 与 subagent_id 用于 Span
-- 配对，Claude/Codex 的同名字段也保留原值。两列可空，旧行保持 NULL。
ALTER TABLE runtime_events ADD COLUMN IF NOT EXISTS native_agent_id text;
ALTER TABLE runtime_events ADD COLUMN IF NOT EXISTS native_tool_id text;

-- +goose Down
ALTER TABLE runtime_events DROP COLUMN IF EXISTS native_tool_id;
ALTER TABLE runtime_events DROP COLUMN IF EXISTS native_agent_id;
