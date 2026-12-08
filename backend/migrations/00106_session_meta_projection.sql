-- +goose Up
-- +goose StatementBegin
-- 会话级读模型：首条 prompt（标题来源）、首条 prompt 时间与最高风险分在写入
-- 时固化到 agent_sessions，页面只读该表，不再每次请求聚合 runtime_events /
-- runtime_judgments。标题文本仍由 runtime.SummarizePrompt 在读侧生成，这里
-- 保存原始（已脱敏）prompt，保持原有标题语义。
ALTER TABLE agent_sessions
    ADD COLUMN IF NOT EXISTS first_prompt text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS first_prompt_at timestamptz,
    ADD COLUMN IF NOT EXISTS risk_score integer NOT NULL DEFAULT 0;

-- 回填首条 prompt：取每个会话最早 (observed_at, sequence) 的带 prompt 事件，
-- 与旧读侧 DISTINCT ON (session_id) ... ORDER BY observed_at, sequence 一致。
WITH first_prompts AS (
    SELECT DISTINCT ON (e.session_id)
           e.session_id,
           e.normalized_fields->>'prompt' AS prompt,
           e.observed_at
    FROM runtime_events e
    WHERE e.session_id IS NOT NULL
      AND COALESCE(e.normalized_fields->>'prompt', '') <> ''
    ORDER BY e.session_id, e.observed_at ASC, e.sequence ASC
)
UPDATE agent_sessions s
SET first_prompt = f.prompt,
    first_prompt_at = f.observed_at
FROM first_prompts f
WHERE s.id = f.session_id;

-- 回填最高风险分：只计恶意/可疑研判，与旧 ListSessions 的 LATERAL 口径一致
-- （不按 shadow 过滤）。runtime_judgments.session_id 是 text，可能保存原生
-- 会话 ID；只有规范 UUID 且与 agent_sessions 同组织时才写入，非法或不存在的
-- 会话安全跳过。风险分只升不降：并发 ingest 已写入的更高分不会被回填覆盖
-- 之外的逻辑重置。
WITH session_risk AS (
    SELECT j.organization_id,
           (j.session_id)::uuid AS session_id,
           MAX(j.risk_score) AS risk_score
    FROM runtime_judgments j
    WHERE j.verdict IN ('malicious', 'suspicious')
      AND j.session_id ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
    GROUP BY j.organization_id, (j.session_id)::uuid
)
UPDATE agent_sessions s
SET risk_score = r.risk_score
FROM session_risk r
WHERE s.organization_id = r.organization_id
  AND s.id = r.session_id;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE agent_sessions
    DROP COLUMN IF EXISTS risk_score,
    DROP COLUMN IF EXISTS first_prompt_at,
    DROP COLUMN IF EXISTS first_prompt;
-- +goose StatementEnd
