-- +goose Up
-- +goose StatementBegin
-- 会话列表 AI 标题：标题由异步 Worker 从首条已脱敏 prompt 生成并固化到
-- agent_sessions；首条 prompt 本身仍保留，生成失败或无 prompt 时列表回退到
-- runtime.SummarizePrompt。标题是模型产物，不是原始证据，也不参与任何判定。
ALTER TABLE agent_sessions
    ADD COLUMN IF NOT EXISTS title text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS title_input_hash text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS title_model_profile text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS title_model_name text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS title_prompt_version text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS title_generated_at timestamptz;

-- 空闲扫描只挑还有首条 prompt、但尚未生成标题的会话；部分索引让扫描不读
-- 已生成标题的行。标题生成不会改写 first_prompt。
CREATE INDEX IF NOT EXISTS agent_sessions_title_pending_idx
    ON agent_sessions (organization_id, id)
    WHERE first_prompt <> '' AND title = '';

-- 每个 (会话, 输入哈希) 最多一条任务：同一 prompt 不重复调用模型，失败任务
-- 也不会被空闲扫描反复重新入队。任务随会话删除级联清理。
CREATE TABLE IF NOT EXISTS runtime_session_title_jobs (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id      uuid        NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    input_hash      text        NOT NULL,
    status          text        NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'skipped')),
    attempt         int         NOT NULL DEFAULT 0,
    available_at    timestamptz NOT NULL DEFAULT now(),
    locked_by       text        NOT NULL DEFAULT '',
    locked_at       timestamptz,
    last_error      text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, session_id, input_hash)
);

CREATE INDEX IF NOT EXISTS runtime_session_title_jobs_claim_idx
    ON runtime_session_title_jobs (status, available_at, created_at);
CREATE INDEX IF NOT EXISTS runtime_session_title_jobs_session_idx
    ON runtime_session_title_jobs (organization_id, session_id, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_session_title_jobs_session_idx;
DROP INDEX IF EXISTS runtime_session_title_jobs_claim_idx;
DROP TABLE IF EXISTS runtime_session_title_jobs;
DROP INDEX IF EXISTS agent_sessions_title_pending_idx;
ALTER TABLE agent_sessions
    DROP COLUMN IF EXISTS title_generated_at,
    DROP COLUMN IF EXISTS title_prompt_version,
    DROP COLUMN IF EXISTS title_model_name,
    DROP COLUMN IF EXISTS title_model_profile,
    DROP COLUMN IF EXISTS title_input_hash,
    DROP COLUMN IF EXISTS title;
-- +goose StatementEnd
